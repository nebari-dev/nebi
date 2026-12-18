// Creating a project (/projects/new), as the prototype's "New project"
// page: the form (Project, Environment, Packages, About the first
// version) or the pixi.toml editor in place of Environment and Packages,
// and Create or Create and install. Part 3 of
// https://github.com/nebari-dev/nebi/issues/740.
//
// - The name is checked as it is typed (GET /projects/validate-name), and
//   the path's placeholder is where the project goes when it is left blank
//   (GET /projects/default-path).
// - The folder button picks a folder in the desktop window
//   (GET /capabilities folder_picker, POST /desktop/pick-folder); in a
//   browser the path is typed.
// - The form and the editor take over from each other: the form writes
//   pixi.toml from its fields, and the editor's pixi.toml is read back into
//   the form, which says what it cannot show (readManifest).
// - POST /projects sends spec from the form and manifest from the editor;
//   each refusal shows at its field, the rest above the buttons.
// - Leaving with changes asks first (the shell's guard).
// - ?mode=toml opens the editor (the projects list's "Create from
//   pixi.toml"). The mode is not kept in the URL after that: the guard
//   would hold a change of the URL as a navigation.

import { Banner } from '@nebi/ui/components/banner';
import { FormField } from '@nebi/ui/components/form-field';
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from '@nebi/ui/components/ui/breadcrumb';
import { Button } from '@nebi/ui/components/ui/button';
import { Input } from '@nebi/ui/components/ui/input';
import { toast } from '@nebi/ui/components/ui/toast';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { cn } from '@nebi/ui/lib/utils';
import { FolderOpen } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { CreateProjectRequest } from '@/api/projects';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';
import { useDefaultPath, useValidateName } from '@/hooks/useProjects';
import {
  useCapabilities,
  useMachinePlatform,
  usePickFolder,
} from '@/hooks/useSystem';
import { useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard';
import { ERROR_TEXT, errorText, fieldError } from '@/lib/errors';
import { useProjectPageState } from '../project-detail/store';
import { type EditorMode, EditorModeSwitch } from './form/EditorModeSwitch';
import { FORM_WIDTH, FormSection } from './form/layout';
import { PackagesEditor } from './form/PackagesEditor';
import { PlatformsField } from './form/PlatformsField';
import { TagsField } from './form/TagsField';
import { TomlEditor } from './form/TomlEditor';
import { useCreateProjectJob, useDebounced } from './hooks';
import {
  DEFAULT_CHANNELS,
  DEFAULT_DESCRIPTION,
  DEFAULT_PACKAGES,
  DEFAULT_TAGS,
  LATEST_TAG,
  manifestFor,
  type PackageRow,
  packageSpec,
  packagesMissingVersion,
  readManifest,
  tagProblem,
  tomlSyntaxError,
  withManifestName,
} from './manifest';

const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b);

/** An absolute path on macOS, Linux or Windows. */
const isAbsolutePath = (path: string) => /^(\/|[A-Za-z]:[\\/]|\\\\)/.test(path);

/** The field of the form a refusal of POST /projects is about, if any. */
function refusalField(error: unknown, mode: EditorMode): string | null {
  if (!(error instanceof ApiError)) return null;
  for (const field of ['name', 'path', 'description', 'tag']) {
    if (fieldError(error, field)) return field;
  }
  if (error.code === 'no_platform') {
    return mode === 'gui' ? 'platforms' : 'manifest';
  }
  if (error.code === 'invalid_manifest' && mode === 'toml') return 'manifest';
  return null;
}

/** What the last create sent, so a refusal shows until its field changes. */
interface Sent {
  mode: EditorMode;
  name: string;
  path: string;
  description: string;
  tags: string[];
  platforms: string[];
  manifest: string;
}

export function Component() {
  // The form starts with this machine's platform (GET /capabilities), so
  // it waits for it: the app reads it at start, so this is seldom seen.
  const machine = useMachinePlatform();
  if (machine === undefined) return null;
  return <CreateProject machine={machine} />;
}

function CreateProject({ machine }: { machine: string }) {
  const navigate = useNavigate();
  const [params] = useSearchParams();
  // A machine pixi has no platform for starts with none.
  const machinePlatforms = machine ? [machine] : [];
  const initialManifest = (name: string) =>
    manifestFor(name, {
      channels: DEFAULT_CHANNELS,
      platforms: machinePlatforms,
      packages: DEFAULT_PACKAGES,
    });

  const [mode, setMode] = useState<EditorMode>(
    params.get('mode') === 'toml' ? 'toml' : 'gui',
  );
  const [name, setName] = useState('');
  const [path, setPath] = useState('');
  const [platforms, setPlatforms] = useState<string[]>(machinePlatforms);
  const [channels, setChannels] = useState<string[]>(DEFAULT_CHANNELS);
  const [packages, setPackages] = useState<PackageRow[]>(DEFAULT_PACKAGES);
  const [manifest, setManifest] = useState(() => initialManifest(''));
  const [tags, setTags] = useState<string[]>(DEFAULT_TAGS);
  const [description, setDescription] = useState(DEFAULT_DESCRIPTION);
  const [submitted, setSubmitted] = useState(false);
  const [sent, setSent] = useState<Sent | null>(null);
  const [createdId, setCreatedId] = useState<string | null>(null);

  const nameRef = useRef<HTMLInputElement>(null);
  const pathRef = useRef<HTMLInputElement>(null);
  const platformsRef = useRef<HTMLInputElement>(null);
  const manifestRef = useRef<HTMLTextAreaElement>(null);
  const descriptionRef = useRef<HTMLInputElement>(null);
  const tagsRef = useRef<HTMLInputElement>(null);
  const packageVersionRef = useRef<HTMLInputElement>(null);

  const capabilities = useCapabilities();
  const pickFolder = usePickFolder();
  const create = useCreateProjectJob();
  const setPageInstall = useProjectPageState((s) => s.setInstall);

  const trimmedName = name.trim();
  const trimmedPath = path.trim();
  const trimmedDescription = description.trim();
  const checkedName = useDebounced(trimmedName);
  // The name is not checked again once a create was sent: when the create
  // job ends, the project queries are read again, and this page, still
  // mounted for a moment, would ask about a name that is now its own
  // project's and be refused.
  const validated = useValidateName(
    create.isPending || createdId ? '' : checkedName,
  );
  const defaultPath = useDefaultPath(checkedName);
  const read = useMemo(() => readManifest(manifest), [manifest]);

  // What each field says. A refusal of the last create shows while its
  // field still holds what was sent.
  const refused = create.error;
  const refusedField = sent ? refusalField(refused, sent.mode) : null;
  const nameTaken =
    checkedName === trimmedName ? fieldError(validated.error, 'name') : null;
  const nameError = !trimmedName
    ? submitted
      ? 'Enter a project name.'
      : null
    : ((refusedField === 'name' && sent?.name === trimmedName
        ? fieldError(refused, 'name')
        : null) ??
      nameTaken ??
      null);
  const pathNotAbsolute = !!trimmedPath && !isAbsolutePath(trimmedPath);
  const pathError =
    (submitted && pathNotAbsolute
      ? 'Enter a full path, such as /home/user/projects/my-data-project.'
      : null) ??
    (refusedField === 'path' && sent?.path === trimmedPath
      ? fieldError(refused, 'path')
      : null) ??
    (pickFolder.error ? errorText(pickFolder.error) : null);
  const platformsError =
    mode !== 'gui'
      ? null
      : submitted && platforms.length === 0
        ? 'Add at least one platform.'
        : refusedField === 'platforms' && same(sent?.platforms, platforms)
          ? errorText(refused)
          : null;
  const syntaxError = mode === 'toml' ? tomlSyntaxError(manifest) : null;
  const manifestError =
    mode !== 'toml'
      ? null
      : submitted && syntaxError
        ? syntaxError
        : submitted && !read.hasWorkspace
          ? 'pixi.toml needs a [workspace] table.'
          : submitted && read.draft.platforms.length === 0
            ? 'List at least one platform in platforms = [ ].'
            : refusedField === 'manifest' && sent?.manifest === manifest
              ? errorText(refused)
              : null;
  const descriptionError =
    submitted && !trimmedDescription
      ? 'Enter a description.'
      : refusedField === 'description' &&
          sent?.description === trimmedDescription
        ? fieldError(refused, 'description')
        : null;
  const tagsError =
    refusedField === 'tag' && same(sent?.tags, tags)
      ? fieldError(refused, 'tag')
      : null;
  const formError = refused && !refusedField ? errorText(refused) : null;

  const dirty =
    !createdId &&
    (!!trimmedName ||
      !!trimmedPath ||
      !same(tags, DEFAULT_TAGS) ||
      description !== DEFAULT_DESCRIPTION ||
      (mode === 'gui'
        ? !same(platforms, machinePlatforms) ||
          !same(packages, DEFAULT_PACKAGES)
        : manifest.trim() !== initialManifest(trimmedName).trim()));
  const guard = useUnsavedChangesGuard(dirty);

  // Once created, the page is left for the project's, which the guard no
  // longer holds: dirty is false from this render on.
  useEffect(() => {
    if (createdId) navigate(`/projects/${createdId}`, { replace: true });
  }, [createdId, navigate]);

  const changeName = (value: string) => {
    setName(value);
    if (mode === 'toml') {
      setManifest((m) => withManifestName(m, value.trim()));
    }
  };

  const switchMode = () => {
    if (mode === 'gui') {
      setManifest(manifestFor(trimmedName, { channels, platforms, packages }));
      setMode('toml');
    } else {
      const { draft, dropped, name: manifestName } = read;
      if (draft.channels.length) setChannels(draft.channels);
      setPlatforms(draft.platforms);
      setPackages(draft.packages);
      if (!trimmedName && manifestName) setName(manifestName);
      setMode('gui');
      if (dropped.length) {
        toast.add({
          type: 'info',
          title: `The form can’t show ${dropped.join(', ')}`,
          description:
            'Those tables were left out. Switch back to the pixi.toml editor to add them again.',
        });
      }
    }
    setSubmitted(false);
  };

  const submit = (install: boolean) => {
    setSubmitted(true);
    const environmentBad =
      mode === 'gui'
        ? platforms.length === 0
        : !!syntaxError ||
          !read.hasWorkspace ||
          read.draft.platforms.length === 0;
    const firstBad = [
      [!trimmedName || !!nameTaken, nameRef],
      [pathNotAbsolute, pathRef],
      [environmentBad, mode === 'gui' ? platformsRef : manifestRef],
      [
        mode === 'gui' && packagesMissingVersion(packages).length > 0,
        packageVersionRef,
      ],
      [!trimmedDescription, descriptionRef],
      [tags.some((t) => t !== LATEST_TAG && tagProblem(t)), tagsRef],
    ].find(([bad]) => bad) as
      | [boolean, { current: HTMLElement | null }]
      | undefined;
    if (firstBad) {
      firstBad[1].current?.focus();
      return;
    }
    const sentTags = tags.filter((t) => t !== LATEST_TAG);
    const body: CreateProjectRequest = {
      name: trimmedName,
      description: trimmedDescription,
      ...(trimmedPath ? { path: trimmedPath } : {}),
      ...(sentTags.length ? { tags: sentTags } : {}),
      ...(install ? { install: true } : {}),
      ...(mode === 'gui'
        ? {
            spec: {
              platforms,
              channels: channels.length ? channels : DEFAULT_CHANNELS,
              packages: packages.map(packageSpec),
            },
          }
        : { manifest }),
    };
    setSent({
      mode,
      name: trimmedName,
      path: trimmedPath,
      description: trimmedDescription,
      tags,
      platforms,
      manifest,
    });
    create.mutate(body, {
      onSuccess: (answer) => {
        const id = answer.project?.id;
        // The project page follows the install with its strips, as it
        // does an install of its own (x10); the version is the first.
        if (id && install && answer.job?.id) {
          setPageInstall(id, { versionId: '', jobId: answer.job.id });
        }
        if (id) setCreatedId(id);
      },
    });
  };

  const canPickFolder = !!capabilities.data?.folder_picker;
  const busy = create.isPending || !!createdId;

  return (
    <main className="flex flex-1 flex-col px-9 pt-9">
      <form
        className="flex flex-1 flex-col"
        onSubmit={(event) => event.preventDefault()}
        noValidate
      >
        <div className={cn(FORM_WIDTH, 'flex flex-col gap-1.5 pb-6')}>
          <Breadcrumb>
            <BreadcrumbList>
              <BreadcrumbItem>
                <BreadcrumbLink render={<Link to="/projects" />}>
                  Projects
                </BreadcrumbLink>
              </BreadcrumbItem>
              <BreadcrumbSeparator />
              <BreadcrumbItem>
                <BreadcrumbPage>New project</BreadcrumbPage>
              </BreadcrumbItem>
            </BreadcrumbList>
          </Breadcrumb>
          <div className="flex flex-wrap items-start justify-between gap-4">
            <h1 className="font-bold text-3xl text-foreground">New project</h1>
            <EditorModeSwitch mode={mode} onSwitch={switchMode} />
          </div>
        </div>

        <div className={FORM_WIDTH}>
          <FormSection
            id="project"
            title="Project"
            intro="Its name, and where its folder goes on this machine."
          >
            <FormField label="Project name" error={nameError}>
              <Input
                ref={nameRef}
                value={name}
                onChange={(event) => changeName(event.target.value)}
                placeholder="e.g., my-data-project"
                autoComplete="off"
                spellCheck={false}
              />
            </FormField>
            <FormField
              label="Path (optional)"
              description="Where the project folder is created. Leave blank to use Nebi’s default location."
              error={pathError}
            >
              <div className="relative">
                <Input
                  ref={pathRef}
                  value={path}
                  onChange={(event) => {
                    setPath(event.target.value);
                    pickFolder.reset();
                  }}
                  placeholder={
                    trimmedName &&
                    checkedName === trimmedName &&
                    defaultPath.data
                      ? defaultPath.data.path
                      : 'e.g., /home/user/projects/my-data-project'
                  }
                  autoComplete="off"
                  spellCheck={false}
                  // The folder button sits where the Input draws its
                  // warning icon, so an invalid path makes room for both.
                  className="pr-10 aria-invalid:pr-16 data-[invalid]:pr-16"
                />
                <FolderButton
                  invalid={!!pathError}
                  available={canPickFolder}
                  choosing={pickFolder.isPending}
                  onChoose={() =>
                    pickFolder.mutate(undefined, {
                      onSuccess: (chosen) => {
                        if (chosen) setPath(chosen);
                      },
                    })
                  }
                />
              </div>
            </FormField>
          </FormSection>

          {mode === 'gui' ? (
            <>
              <FormSection
                id="environment"
                title="Environment"
                intro="The platforms pixi solves this project for."
              >
                <PlatformsField
                  machine={machine}
                  value={platforms}
                  onChange={setPlatforms}
                  error={platformsError}
                  inputRef={platformsRef}
                />
              </FormSection>
              <FormSection
                id="packages"
                title="Packages"
                intro="Add packages to install in this project. Leave the version blank to allow any version."
              >
                <PackagesEditor
                  packages={packages}
                  onChange={setPackages}
                  labelledBy="packages-heading"
                  showMissingVersions={submitted}
                  missingVersionRef={packageVersionRef}
                />
              </FormSection>
            </>
          ) : (
            <FormSection
              id="toml"
              title="pixi.toml"
              intro="Platforms, channels and dependencies. Tags and the description aren’t part of pixi.toml, so they’re set below."
            >
              <div className="flex flex-col gap-1">
                <TomlEditor
                  value={manifest}
                  onChange={setManifest}
                  invalid={!!manifestError}
                  describedBy={manifestError ? 'toml-error' : undefined}
                  textareaRef={manifestRef}
                />
                {manifestError && (
                  <p
                    id="toml-error"
                    className="text-destructive-foreground text-xs"
                  >
                    {manifestError}
                  </p>
                )}
              </div>
            </FormSection>
          )}

          <FormSection
            id="about"
            title="About the first version"
            intro="Shown in the version list and on the version’s page."
          >
            <FormField label="Description" error={descriptionError}>
              <Input
                ref={descriptionRef}
                value={description}
                onChange={(event) => setDescription(event.target.value)}
                autoComplete="off"
              />
            </FormField>
            <TagsField
              value={tags}
              onChange={setTags}
              error={tagsError}
              inputRef={tagsRef}
            />
          </FormSection>

          {formError && (
            <Banner
              variant="destructive"
              title="Couldn’t create the project"
              description={formError}
              className="mb-6"
            />
          )}
        </div>

        <footer className="sticky bottom-0 z-10 -mx-9 mt-auto bg-canvas px-9">
          <div
            className={cn(
              FORM_WIDTH,
              'flex items-center justify-between gap-4 border-border border-t py-3',
            )}
          >
            <Button
              type="button"
              variant="ghost"
              onClick={() => navigate('/projects')}
            >
              Cancel
            </Button>
            <div className="flex items-center gap-2">
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                loading={busy && !create.variables?.install}
                onClick={() => submit(false)}
              >
                Create
              </Button>
              <Button
                type="button"
                disabled={busy}
                loading={busy && !!create.variables?.install}
                onClick={() => submit(true)}
              >
                Create and install
              </Button>
            </div>
          </div>
        </footer>
      </form>
      <UnsavedChangesDialog
        guard={guard}
        title="Discard new project?"
        description="Any filled data will be discarded."
      />
    </main>
  );
}

/**
 * The folder button in the path field. The desktop window shows its
 * native folder dialog; a browser has none, so the button says why it does
 * nothing and the path is typed.
 */
function FolderButton({
  invalid,
  available,
  choosing,
  onChoose,
}: {
  invalid: boolean;
  available: boolean;
  choosing: boolean;
  onChoose: () => void;
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Choose a folder"
            aria-disabled={available ? undefined : true}
            loading={choosing}
            className={cn(
              'absolute top-1/2 -translate-y-1/2 text-muted-foreground',
              invalid ? 'right-9' : 'right-1.5',
              !available &&
                'cursor-not-allowed opacity-50 hover:bg-transparent',
            )}
            onClick={available ? onChoose : undefined}
          />
        }
      >
        <FolderOpen className="size-[18px]" />
      </TooltipTrigger>
      <TooltipContent>
        {available ? 'Choose a folder' : ERROR_TEXT.folder_picker_unavailable}
      </TooltipContent>
    </Tooltip>
  );
}
