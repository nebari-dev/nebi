// Import a project from the server: "Import and install this project?",
// "Import this project?" and "Import another copy of this project?", as the
// prototype has them, with the path the API also takes. The name is
// checked as it is typed (taken here, ignoring case, and the name rule);
// the project is read from the server first, so a project that is gone or
// no longer shared is reported before anything is created; then the
// server_import job runs, watched by the frame's toasts.
import { Banner } from '@nebi/ui/components/banner';
import { FormField } from '@nebi/ui/components/form-field';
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
import { FolderOpen, TriangleAlert } from 'lucide-react';
import { type FormEvent, useMemo, useState } from 'react';
import { isApiError } from '@/api/errors';
import type { Schemas } from '@/api/types';
import {
  useDefaultPath,
  useProjects,
  useValidateName,
} from '@/hooks/useProjects';
import { useCapabilities, usePickFolder } from '@/hooks/useSystem';
import { errorText, fieldError } from '@/lib/errors';
import { importCancelled } from '@/lib/jobs';
import { defaultImportName } from './format';
import { useCheckServerProject, useImportServerProject } from './hooks';

export type ServerProject = Schemas['api.ServerProject'];

/** Which of the three dialogs: the row's button, its menu's Import, or another copy. */
export type ImportKind = 'import-install' | 'import' | 'copy';

const TAKEN = 'A project with this name already exists.';
const EMPTY = 'Enter a name.';

const TITLES: Record<ImportKind, string> = {
  'import-install': 'Import and install this project?',
  import: 'Import this project?',
  copy: 'Import another copy of this project?',
};

interface ImportServerProjectDialogProps {
  project: ServerProject;
  kind: ImportKind;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Called once the dialog is closed and its exit animation ended. */
  onClosed?: () => void;
}

export function ImportServerProjectDialog({
  project,
  kind,
  open,
  onOpenChange,
  onClosed,
}: ImportServerProjectDialogProps) {
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      onOpenChangeComplete={(next) => {
        if (!next) onClosed?.();
      }}
    >
      <DialogContent className="max-w-[520px]">
        {open ? (
          <ImportForm
            project={project}
            kind={kind}
            onDone={() => onOpenChange(false)}
          />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

function ImportForm({
  project,
  kind,
  onDone,
}: {
  project: ServerProject;
  kind: ImportKind;
  onDone: () => void;
}) {
  const serverName = project.name ?? '';
  const projects = useProjects();
  const localNames = useMemo(
    () =>
      new Set(
        (projects.data?.projects ?? []).map((p) =>
          (p.name ?? '').toLowerCase(),
        ),
      ),
    [projects.data],
  );
  const isTaken = (name: string) => localNames.has(name.trim().toLowerCase());

  const [name, setName] = useState(() =>
    defaultImportName(serverName, kind, isTaken),
  );
  const [touched, setTouched] = useState(false);
  const [path, setPath] = useState('');
  const [submitError, setSubmitError] = useState<unknown>(null);
  // Set once the import is sent: the name is no longer checked, as the
  // new project takes it (and the lists are read again) before the dialog
  // closes.
  const [sent, setSent] = useState(false);

  const trimmed = name.trim();
  const install = kind === 'import-install';
  const validation = useValidateName(sent ? '' : trimmed);
  const defaultPath = useDefaultPath(trimmed);
  const capabilities = useCapabilities();
  const pickFolder = usePickFolder();
  const check = useCheckServerProject();
  const importProject = useImportServerProject({
    running: `Importing ${trimmed}…`,
    completed: (job) => ({
      title: job.install
        ? `${trimmed} imported and installed`
        : `${trimmed} imported`,
      description: '',
    }),
    failed: `Couldn’t import ${trimmed}`,
    cancelled: importCancelled(trimmed),
  });

  const nameError = (() => {
    if (sent) return null;
    if (!trimmed) return touched ? EMPTY : null;
    if (isTaken(trimmed)) return TAKEN;
    const live = validation.error;
    if (isApiError(live) && live.code === 'name_taken') return TAKEN;
    if (isApiError(live) && live.code === 'invalid_name')
      return errorText(live);
    if (isApiError(submitError) && submitError.code === 'name_taken') {
      return TAKEN;
    }
    return fieldError(submitError, 'name') ?? null;
  })();
  const pathError = fieldError(submitError, 'path') ?? null;
  const dialogError =
    submitError && !fieldError(submitError, 'name') && !pathError
      ? errorText(submitError)
      : null;
  const busy = check.isPending || importProject.isPending || sent;
  const blocked =
    !sent && (!trimmed || isTaken(trimmed) || nameError === TAKEN);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    setSubmitError(null);
    if (blocked || nameError) return;
    try {
      await check.mutateAsync(project.id as string);
    } catch (error) {
      setSubmitError(error);
      return;
    }
    setSent(true);
    importProject.mutate(
      {
        server_project_id: project.id as string,
        name: trimmed,
        path: path.trim() || undefined,
        install,
      },
      {
        onSuccess: onDone,
        onError: (error) => {
          setSent(false);
          setSubmitError(error);
        },
      },
    );
  };

  const choose = () =>
    pickFolder.mutate(undefined, {
      onSuccess: (picked) => {
        if (picked) setPath(picked);
      },
      onError: setSubmitError,
    });

  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <DialogHeader>
        <DialogTitle>{TITLES[kind]}</DialogTitle>
        <DialogDescription>
          {kind === 'copy'
            ? `${serverName} is already on this machine. Enter a name for the new copy. Both copies stay linked to the same project on the server.`
            : 'Enter a name for the project on this machine.'}
        </DialogDescription>
      </DialogHeader>
      <FormField label="Project name" error={nameError}>
        {(control) => (
          <Input
            {...control}
            value={name}
            onChange={(event) => {
              setName(event.target.value);
              setTouched(true);
              setSubmitError(null);
            }}
            onFocus={(event) => event.currentTarget.select()}
            autoFocus
            spellCheck={false}
            autoComplete="off"
          />
        )}
      </FormField>
      <FormField
        label="Path (optional)"
        error={pathError}
        description="Where the project folder is created. Leave blank to use Nebi’s default location."
      >
        {(control) => (
          <div className="flex gap-2">
            <Input
              {...control}
              value={path}
              onChange={(event) => {
                setPath(event.target.value);
                setSubmitError(null);
              }}
              placeholder={
                defaultPath.data?.path
                  ? `e.g., ${defaultPath.data.path}`
                  : 'e.g., /home/user/projects/my-data-project'
              }
              spellCheck={false}
              autoComplete="off"
            />
            {capabilities.data?.folder_picker ? (
              <Button
                type="button"
                variant="outline"
                size="icon"
                aria-label="Choose a folder"
                loading={pickFolder.isPending}
                onClick={choose}
              >
                <FolderOpen aria-hidden="true" />
              </Button>
            ) : null}
          </div>
        )}
      </FormField>
      {dialogError ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title={`Couldn’t import ${serverName}`}
          description={dialogError}
        />
      ) : null}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          render={<button type="submit" />}
          disabled={blocked}
          loading={busy}
          loadingText={install ? 'Import and install' : 'Import'}
        >
          {install ? 'Import and install' : 'Import'}
        </Button>
      </DialogFooter>
    </form>
  );
}
