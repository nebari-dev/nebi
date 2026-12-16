// The working copy of the installed version (GET /projects/{id}/working-copy):
// a banner when the project folder's pixi.toml or pixi.lock was changed by
// hand, with "Save as a version" (POST /working-copy/record, a description
// required), or when the folder is missing. The prototype has no such
// state; it is built in the language of its banners and dialogs.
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
import { versionName } from '@nebi/ui/lib/version-name';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { TriangleAlert } from 'lucide-react';
import {
  type FormEvent,
  type RefObject,
  useEffect,
  useId,
  useRef,
  useState,
} from 'react';
import { projectsApi } from '@/api/projects';
import { projectKeys, useWorkingCopy } from '@/hooks/useProjects';
import { versionKeys } from '@/hooks/useVersions';
import { errorText, fieldError } from '@/lib/errors';

export function WorkingCopyBanner({ projectId }: { projectId: string }) {
  const workingCopy = useWorkingCopy(projectId);
  const [saving, setSaving] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const status = workingCopy.data?.status;
  if (status === 'missing') {
    return (
      <Banner
        variant="warning"
        icon={<TriangleAlert aria-hidden="true" />}
        title="The project folder is missing"
        description="Its pixi.toml is gone from this machine. Install a version to write it again."
      />
    );
  }
  if (status !== 'modified') return null;
  return (
    <>
      <Banner
        variant="warning"
        icon={<TriangleAlert aria-hidden="true" />}
        title="Changes that aren’t in a version"
        description="The pixi.toml or pixi.lock in the project folder was changed outside Nebi."
        action={
          <Button
            ref={button}
            variant="outline"
            size="xs"
            onClick={() => setSaving(true)}
          >
            Save as a version
          </Button>
        }
      />
      <RecordDialog
        projectId={projectId}
        open={saving}
        onOpenChange={setSaving}
        finalFocus={button}
      />
    </>
  );
}

function RecordDialog({
  projectId,
  open,
  onOpenChange,
  finalFocus,
}: {
  projectId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  finalFocus: RefObject<HTMLElement | null>;
}) {
  const queryClient = useQueryClient();
  const [description, setDescription] = useState('');
  const [missing, setMissing] = useState(false);
  const id = useId();
  // A record solves nothing and starts no job: the version is recorded at
  // once (201).
  const record = useMutation({
    mutationFn: (text: string) =>
      projectsApi.recordWorkingCopy(projectId, { description: text }),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({
          queryKey: versionKeys.project(projectId),
        }),
        queryClient.invalidateQueries({ queryKey: projectKeys.all }),
      ]),
  });
  const { reset } = record;
  useEffect(() => {
    if (!open) {
      setDescription('');
      setMissing(false);
      reset();
    }
  }, [open, reset]);
  const descriptionError =
    (missing ? 'Enter a description.' : undefined) ??
    fieldError(record.error, 'description');
  const otherError =
    record.error && !fieldError(record.error, 'description')
      ? errorText(record.error)
      : null;
  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    const text = description.trim();
    if (!text) {
      setMissing(true);
      return;
    }
    record.mutate(text, {
      onSuccess: (answer) => {
        const saved = answer?.version;
        toast.add({
          type: 'success',
          title: 'Version created',
          description: saved?.id
            ? versionName({ id: saved.id, description: saved.description })
            : undefined,
        });
        onOpenChange(false);
      },
    });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[520px]" finalFocus={finalFocus}>
        <form onSubmit={submit} noValidate className="grid gap-4">
          <DialogHeader>
            <DialogTitle>Save your changes as a version</DialogTitle>
            <DialogDescription>
              The project folder’s pixi.toml and pixi.lock become a new version
              on top of the newest.
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-1.5">
            <label htmlFor={id} className="font-medium text-foreground text-sm">
              Description
            </label>
            <Input
              id={id}
              value={description}
              onChange={(e) => {
                setDescription(e.target.value);
                setMissing(false);
              }}
              placeholder="e.g., Swapped tensorflow for scikit-learn"
              aria-invalid={descriptionError ? true : undefined}
              aria-describedby={descriptionError ? `${id}-error` : undefined}
            />
            {descriptionError ? (
              <p
                id={`${id}-error`}
                className="text-destructive-foreground text-sm"
              >
                {descriptionError}
              </p>
            ) : null}
          </div>
          {otherError ? (
            <Banner
              variant="destructive"
              title="Couldn’t save the version"
              description={otherError}
            />
          ) : null}
          <DialogFooter>
            <DialogClose render={<Button variant="secondary" />}>
              Cancel
            </DialogClose>
            <Button loading={record.isPending} onClick={() => submit()}>
              Save as a version
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
