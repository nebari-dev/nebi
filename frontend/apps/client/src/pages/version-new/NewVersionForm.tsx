// The new-version form. The form edits the platforms and the
// [dependencies] table of the version it starts from; the pixi.toml editor
// edits the whole file. What is sent (POST /projects/{id}/versions):
// nothing but the description and tags when nothing changed (an unchanged
// copy), spec when only the form's fields changed, and manifest when the
// pixi.toml text changed. Packages the form can't show (a build, a
// channel, a path, extras) open the editor instead, so nothing is lost.
import { Banner } from '@nebi/ui/components/banner';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { Input } from '@nebi/ui/components/ui/input';
import { toast } from '@nebi/ui/components/ui/toast';
import { VersionName } from '@nebi/ui/components/version-name';
import { cn } from '@nebi/ui/lib/utils';
import { versionName } from '@nebi/ui/lib/version-name';
import { CodeXml, SquarePen } from 'lucide-react';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { ProjectDetail } from '@/api/types';
import type { CreateVersionRequest, VersionSpec } from '@/api/versions';
import { UnsavedChangesDialog } from '@/components/UnsavedChangesDialog';
import { useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard';
import { codeText, errorText, fieldError } from '@/lib/errors';
import { editableTags, type PageVersion } from '../project-detail/model';
import { Breadcrumb } from '../project-detail/ui';
import { ChipsField } from './ChipsField';
import { useCreateVersionFromPage } from './hooks';
import { PackagesEditor } from './PackagesEditor';
import { TomlEditor } from './TomlEditor';
import {
  describeChanges,
  type FormPackage,
  isPlatformName,
  PLATFORM_NAMES,
  patchManifest,
  platformLabel,
  readManifest,
  splitSpec,
} from './toml';

const WIDTH = 'mx-auto w-full max-w-[1080px]';

function Section({
  id,
  title,
  intro,
  children,
}: {
  id: string;
  title: string;
  intro: string;
  children: ReactNode;
}) {
  return (
    <section
      aria-labelledby={`${id}-heading`}
      className="grid grid-cols-[280px_minmax(0,1fr)] gap-12 border-border border-t py-6 first:border-t-0 max-[900px]:grid-cols-1 max-[900px]:gap-4"
    >
      <div className="flex flex-col gap-1">
        <h2
          id={`${id}-heading`}
          className="font-semibold text-base text-foreground"
        >
          {title}
        </h2>
        <p className="text-muted-foreground text-sm">{intro}</p>
      </div>
      <div className="flex min-w-0 flex-col gap-6">{children}</div>
    </section>
  );
}

const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b);

/** The conda packages of a specification the form can show, and the rest. */
function formPackages(spec: VersionSpec): {
  packages: FormPackage[];
  unsupported: string[];
} {
  const packages: FormPackage[] = [];
  const unsupported: string[] = [];
  for (const d of spec.dependencies ?? []) {
    if (d.kind === 'pypi' || !d.name) continue;
    if (d.build || d.channel || d.source || d.other) unsupported.push(d.name);
    else packages.push({ name: d.name, spec: d.version || '*' });
  }
  return { packages, unsupported };
}

interface NewVersionFormProps {
  project: ProjectDetail;
  versions: PageVersion[];
  source: PageVersion;
  spec: VersionSpec;
  manifest: string;
}

export function NewVersionForm({
  project,
  versions,
  source,
  spec,
  manifest,
}: NewVersionFormProps) {
  const projectId = project.id ?? '';
  const navigate = useNavigate();
  const original = formPackages(spec);
  const originalPlatforms = spec.platforms ?? [];
  const originalChannels = (spec.channels ?? [])
    .map((c) => c.name ?? '')
    .filter(Boolean);
  const [mode, setMode] = useState<'gui' | 'toml'>(
    original.unsupported.length > 0 ? 'toml' : 'gui',
  );
  const [platforms, setPlatforms] = useState(originalPlatforms);
  const [channels, setChannels] = useState(originalChannels);
  const [packages, setPackages] = useState(original.packages);
  const [toml, setToml] = useState(manifest);
  const [description, setDescription] = useState<string | null>(null);
  const [tags, setTags] = useState<string[]>([]);
  const [submitted, setSubmitted] = useState(false);
  const [olderBase, setOlderBase] = useState<{ install: boolean } | null>(null);
  const [leaveTo, setLeaveTo] = useState<string | null>(null);
  const descriptionInput = useRef<HTMLInputElement>(null);

  const read = mode === 'toml' ? readManifest(toml) : null;
  const current = read ? read.dependencies : packages;
  const suggestion = describeChanges(original.packages, current);
  const text = description ?? suggestion ?? '';
  const trimmed = text.trim();
  const guiChanged =
    !same(platforms, originalPlatforms) ||
    !same(channels, originalChannels) ||
    !same(packages, original.packages);
  const tomlChanged = toml.trim() !== manifest.trim();
  const dirty =
    leaveTo === null &&
    (guiChanged || tomlChanged || tags.length > 0 || description !== null);

  const create = useCreateVersionFromPage(projectId, trimmed, source);
  const guard = useUnsavedChangesGuard(dirty);
  // Leave once the guard is off: after a create, or a cancel with no change.
  useEffect(() => {
    if (leaveTo !== null) navigate(leaveTo, { replace: true });
  }, [leaveTo, navigate]);

  const back = `/projects/${projectId}/versions/${source.id}`;
  const err = create.error;
  const code = err instanceof ApiError ? err.code : '';
  const descriptionError =
    (submitted && !trimmed ? 'Enter a description.' : undefined) ??
    fieldError(err, 'description');
  const platformError =
    mode === 'gui'
      ? submitted && platforms.length === 0
        ? 'Add at least one platform.'
        : code === 'no_platform'
          ? errorText(err)
          : null
      : null;
  const tomlError =
    mode === 'toml'
      ? submitted && read && !read.hasWorkspace
        ? 'pixi.toml needs a [workspace] table.'
        : submitted && read && read.platforms.length === 0
          ? 'List at least one platform in platforms = [ ].'
          : code === 'invalid_manifest' || code === 'no_platform'
            ? errorText(err)
            : null
      : null;
  const tagError =
    code === 'tag_exists'
      ? `${errorText(err)} Move it from the version’s page.`
      : (fieldError(err, 'tag') ?? null);
  const shownElsewhere =
    !!descriptionError ||
    !!platformError ||
    !!tomlError ||
    !!tagError ||
    code === 'older_base';
  const otherError = err && !shownElsewhere ? errorText(err) : null;

  const switchMode = () => {
    if (mode === 'gui') {
      if (guiChanged)
        setToml(patchManifest(toml, { platforms, dependencies: packages }));
      setMode('toml');
    } else {
      const r = readManifest(toml);
      if (r.unsupported.length > 0) {
        toast.add({
          type: 'error',
          title: `The form can’t show ${r.unsupported.join(', ')}`,
          description: 'Keep editing them in the pixi.toml editor.',
        });
        return;
      }
      setPlatforms(r.platforms);
      if (r.channels.length) setChannels(r.channels);
      setPackages(r.dependencies);
      setMode('gui');
    }
    create.reset();
    setSubmitted(false);
  };

  const body = (
    install: boolean,
    allowOlderBase: boolean,
  ): CreateVersionRequest => {
    const out: CreateVersionRequest = {
      from_version_id: source.id,
      description: trimmed,
      tags: tags.length ? tags : undefined,
      install: install || undefined,
      allow_older_base: allowOlderBase || undefined,
    };
    if (mode === 'toml') {
      if (tomlChanged) out.manifest = toml;
    } else if (tomlChanged) {
      out.manifest = patchManifest(toml, { platforms, dependencies: packages });
    } else if (guiChanged) {
      out.spec = {
        platforms,
        channels,
        packages: packages.map((p) => {
          const [op, constraint] = splitSpec(p.spec);
          return {
            name: p.name,
            operator: op === 'none' ? '' : op,
            constraint,
          };
        }),
      };
    }
    return out;
  };

  const submit = (install: boolean, allowOlderBase = false) => {
    setSubmitted(true);
    create.reset();
    const tomlBad =
      mode === 'toml' && (!read?.hasWorkspace || read.platforms.length === 0);
    const guiBad = mode === 'gui' && platforms.length === 0;
    if (!trimmed || tomlBad || guiBad) {
      if (!trimmed) descriptionInput.current?.focus();
      return;
    }
    create.mutate(body(install, allowOlderBase), {
      onSuccess: (answer) => {
        const created = answer?.version;
        if (created?.id) {
          const name = versionName({ ...created, id: created.id });
          toast.add({
            type: 'success',
            title: 'Version created',
            description: `${name}, from ${versionName(source)}`,
          });
          if (answer?.install_error) {
            toast.add({
              type: 'error',
              title: 'Version couldn’t install',
              description: codeText(answer.install_error, answer.install_error),
            });
          }
          setLeaveTo(`/projects/${projectId}/versions/${created.id}`);
        } else {
          setLeaveTo(`/projects/${projectId}`);
        }
      },
      onError: (error) => {
        if (error instanceof ApiError && error.code === 'older_base') {
          setOlderBase({ install });
        }
      },
    });
  };

  const latest = versions.find((v) => v.id === project.latest_version_id);
  const suggestions = [...new Set(versions.flatMap(editableTags))];

  return (
    <main className="flex flex-1 flex-col px-9 pt-9">
      <form
        className="flex flex-1 flex-col"
        onSubmit={(e) => e.preventDefault()}
        noValidate
      >
        <div className={cn(WIDTH, 'flex flex-col gap-1.5 pb-6')}>
          <Breadcrumb
            items={[
              ['Projects', '/projects'],
              [project.name ?? '', back],
              ['New version'],
            ]}
          />
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="flex flex-col gap-1.5">
              <h1 className="font-bold text-3xl text-foreground">
                New version of {project.name}
              </h1>
              <p className="text-muted-foreground-strong text-sm">
                Starts from <VersionName version={source} />. That version stays
                as it is, and the new one goes on top of the newest.
              </p>
            </div>
            <div className="flex w-[300px] max-w-full shrink-0 flex-col items-end gap-0.5">
              <Button type="button" variant="outline" onClick={switchMode}>
                {mode === 'gui' ? (
                  <CodeXml aria-hidden="true" />
                ) : (
                  <SquarePen aria-hidden="true" />
                )}
                {mode === 'gui' ? 'Open in TOML editor' : 'Open in GUI editor'}
              </Button>
              {mode === 'toml' ? (
                <p className="text-right text-muted-foreground text-sm">
                  You may lose some data that isn’t supported in the GUI editor.
                </p>
              ) : null}
            </div>
          </div>
        </div>
        <div className={WIDTH}>
          {mode === 'gui' ? (
            <>
              <Section
                id="environment"
                title="Environment"
                intro="The platforms pixi solves this version for."
              >
                <ChipsField
                  id="platforms"
                  label="Platforms"
                  values={platforms}
                  onChange={setPlatforms}
                  options={Object.keys(PLATFORM_NAMES)}
                  labelOf={platformLabel}
                  custom={(typed) => {
                    const t = typed.toLowerCase();
                    return t && isPlatformName(t) ? t : null;
                  }}
                  placeholder="Add a platform"
                  emptyText="No match. Type pixi’s name for it, e.g. linux-ppc64le."
                  description="Starts with that version’s platforms. For uncommon platforms, type pixi’s name (e.g. linux-ppc64le)."
                  error={platformError}
                />
              </Section>
              <Section
                id="packages"
                title="Packages"
                intro="Starts with that version’s packages. Leave the version blank to allow any version."
              >
                <PackagesEditor
                  packages={packages}
                  onChange={setPackages}
                  labelledBy="packages-heading"
                />
              </Section>
            </>
          ) : (
            <Section
              id="toml"
              title="pixi.toml"
              intro="Starts with that version’s pixi.toml. Tags and the description aren’t part of pixi.toml, so they’re set below."
            >
              <div className="flex flex-col gap-1">
                {original.unsupported.length > 0 && !tomlChanged ? (
                  <p className="text-muted-foreground-strong text-sm">
                    The form can’t show {original.unsupported.join(', ')}, so
                    this version opens in the pixi.toml editor.
                  </p>
                ) : null}
                <TomlEditor
                  value={toml}
                  onChange={setToml}
                  invalid={!!tomlError}
                  describedBy={tomlError ? 'toml-error' : undefined}
                />
                {tomlError ? (
                  <p
                    id="toml-error"
                    className="text-destructive-foreground text-xs"
                  >
                    {tomlError}
                  </p>
                ) : null}
              </div>
            </Section>
          )}
          <Section
            id="about"
            title="About this version"
            intro="Shown in the version list and on the version’s page."
          >
            <div className="flex w-full min-w-0 flex-col gap-1">
              <label
                htmlFor="version-description"
                className="font-medium text-foreground text-sm"
              >
                Description
              </label>
              <Input
                id="version-description"
                ref={descriptionInput}
                value={text}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="e.g., Swapped tensorflow for scikit-learn"
                autoComplete="off"
                aria-invalid={descriptionError ? true : undefined}
                aria-describedby="version-description-help"
              />
              {descriptionError ? (
                <p
                  id="version-description-help"
                  className="text-destructive-foreground text-xs"
                >
                  {descriptionError}
                </p>
              ) : description === null && suggestion ? (
                <p
                  id="version-description-help"
                  className="text-muted-foreground text-sm"
                >
                  Suggested from your changes.
                </p>
              ) : null}
            </div>
            <ChipsField
              id="version-tags"
              label="Tags (optional)"
              values={tags}
              onChange={setTags}
              options={suggestions}
              custom={(typed) => (typed && typed !== 'latest' ? typed : null)}
              placeholder="Add a tag"
              emptyText="Type a name and press Enter."
              description="A tag stays with this version until a newer version uses the same tag. latest does this automatically."
              error={tagError}
            />
          </Section>
          {otherError ? (
            <Banner
              variant="destructive"
              title="Couldn’t create the version"
              description={otherError}
              className="mb-6"
            />
          ) : null}
        </div>
        <footer className="sticky bottom-0 z-10 -mx-9 mt-auto bg-canvas px-9">
          <div
            className={cn(
              WIDTH,
              'flex items-center justify-between gap-4 border-border border-t py-3',
            )}
          >
            <Button
              type="button"
              variant="ghost"
              onClick={() => navigate(back)}
            >
              Cancel
            </Button>
            <div className="flex items-center gap-2">
              <Button
                type="button"
                variant="secondary"
                loading={create.isPending && !create.variables?.install}
                disabled={create.isPending}
                onClick={() => submit(false)}
              >
                Create version
              </Button>
              <Button
                type="button"
                loading={create.isPending && !!create.variables?.install}
                disabled={create.isPending}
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
        title="Discard new version?"
        description={`Your changes are discarded. ${versionName(source)} stays as it is.`}
      />
      <Dialog
        open={olderBase !== null}
        onOpenChange={(open) => {
          if (!open) setOlderBase(null);
        }}
      >
        <DialogContent className="max-w-[520px]">
          <DialogHeader>
            <DialogTitle>Start from an older version?</DialogTitle>
            <DialogDescription>
              {latest ? (
                <>
                  <VersionName version={source} /> isn’t the newest version. The
                  new version leaves out what came after it, up to{' '}
                  <VersionName version={latest} />.
                </>
              ) : (
                errorText(err)
              )}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose render={<Button variant="secondary" />}>
              Go back
            </DialogClose>
            <Button
              onClick={() => {
                const install = olderBase?.install ?? false;
                setOlderBase(null);
                submit(install, true);
              }}
            >
              Create anyway
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </main>
  );
}
