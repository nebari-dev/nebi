// "New versions on the server" (screens/c51--dialog, c53, x40, x41): the
// project's unpushed versions do not build on the server's latest. It
// lists the server's versions this machine lacks, newest first, and
// offers "Keep mine" (rebase, and push when Push to server opened it) or
// "Use the server's" (delete the unpushed versions shown and pull).
// "Compare newest versions" opens the compare screen with the server's
// newest version as the base and this machine's newest as the other.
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
import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import type { Version } from '@/api/types';
import { RadioCards } from './RadioCards';
import type { MissingVersion } from './store';
import { VersionList } from './VersionList';
import { versions as nVersions } from './words';

type Choice = 'keep' | 'server';

interface VersionsDialogProps {
  projectId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The server's versions this machine lacks, the first first. */
  missing: MissingVersion[];
  /** This machine's unpushed versions, newest first. */
  unpushed: (Version & { id: string })[];
  /** Set when Push to server opened the dialog: the version to push. */
  pushVersionId?: string;
  onKeepMine: () => void;
  onUseServers: () => void;
}

export function VersionsDialog(props: VersionsDialogProps) {
  const [choice, setChoice] = useState<Choice>('keep');
  const [wasOpen, setWasOpen] = useState(props.open);
  if (props.open !== wasOpen) {
    setWasOpen(props.open);
    if (props.open) setChoice('keep');
  }
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className="max-w-[560px]">
        <Body {...props} choice={choice} setChoice={setChoice} />
      </DialogContent>
    </Dialog>
  );
}

function Body({
  projectId,
  onOpenChange,
  missing,
  unpushed,
  pushVersionId,
  onKeepMine,
  onUseServers,
  choice,
  setChoice,
}: VersionsDialogProps & {
  choice: Choice;
  setChoice: (choice: Choice) => void;
}) {
  const navigate = useNavigate();
  const server = [...missing].reverse().filter((v) => !!v.id);
  const count = unpushed.length;
  const newest = unpushed[0];
  const installed = unpushed.some((v) => v.installed);
  const selectedAt = pushVersionId
    ? unpushed.findIndex((v) => v.id === pushVersionId)
    : -1;
  // Only the selected version (and the ones it builds on) is pushed; the
  // unpushed versions newer than it stay here.
  const staying = selectedAt > 0 ? selectedAt : 0;
  const keepText = pushVersionId
    ? staying > 0
      ? `Only the version you selected is pushed; your other ${staying === 1 ? 'version stays' : `${staying} versions stay`} on this machine. The server’s versions stay, but their changes aren’t in yours.`
      : 'Your versions are pushed and become the latest. The server’s versions stay, but their changes aren’t in yours.'
    : 'Your versions become the latest. The server’s versions stay, but their changes aren’t in yours. Nothing is pushed yet.';
  const serverText = `Your ${count === 1 ? 'version is' : `${count} versions are`} deleted from this machine${installed ? ', including the installed one. Nothing is installed afterwards.' : '.'}`;

  const compare = () => {
    const base = server[0]?.id;
    const to = newest?.id;
    if (!base || !to) return;
    onOpenChange(false);
    navigate(`/projects/${projectId}/compare?base=${base}&to=${to}`);
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>New versions on the server</DialogTitle>
        <DialogDescription>
          Choose what to do with your unpushed versions.
        </DialogDescription>
      </DialogHeader>
      <VersionList
        heading={nVersions(server.length)}
        link={
          server.length && newest ? (
            <Button
              variant="link"
              size="xs"
              className="h-auto p-0"
              onClick={compare}
            >
              Compare newest versions
            </Button>
          ) : null
        }
        versions={server.map((v) => ({
          id: v.id as string,
          description: v.description,
          who: v.author || v.pushed_by,
          at: v.created_at,
        }))}
      />
      <RadioCards<Choice>
        label="What to do with your unpushed versions"
        value={choice}
        onChange={setChoice}
        options={[
          { value: 'keep', label: 'Keep mine', description: keepText },
          {
            value: 'server',
            label: 'Use the server’s',
            description: serverText,
          },
        ]}
      />
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        {choice === 'keep' ? (
          <Button
            onClick={() => {
              onOpenChange(false);
              onKeepMine();
            }}
          >
            {pushVersionId ? 'Keep mine and push' : 'Keep mine'}
          </Button>
        ) : (
          <Button
            variant="destructive"
            onClick={() => {
              onOpenChange(false);
              onUseServers();
            }}
          >
            Delete mine and use the server’s
          </Button>
        )}
      </DialogFooter>
    </>
  );
}
