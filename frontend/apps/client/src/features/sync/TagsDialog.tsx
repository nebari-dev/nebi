// "Tags differ from the server" (screens/c56--dialog, c57--dialog, c58):
// tags that changed here and on the server since the two last agreed. It
// lists each tag with the version the server has it on and the one it is
// on here, in a list that scrolls, and offers "Keep mine" or "Use the
// server's". It names exactly the tags it showed (assumption 34 of
// https://github.com/nebari-dev/nebi/issues/740), so a tag a teammate
// moved while it was open is asked about again.
//
// Opened by Push to server, "Keep mine" is selected and pushes over the
// server's tags ("Push my tags"). Opened by Pull or by the banner's
// Choose, "Use the server's" is selected; "Keep mine" from the banner
// sends nothing (assumption 48), and from Pull it pulls the versions and
// leaves the tags.
import { Badge } from '@nebi/ui/components/ui/badge';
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
import { shortId } from '@nebi/ui/lib/version-name';
import { useState } from 'react';
import type { Version } from '@/api/types';
import { isUnpushed } from './hooks';
import { RadioCards } from './RadioCards';
import type { TagSync } from './store';

type Choice = 'keep' | 'server';

interface TagsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  mode: 'push' | 'pull' | 'banner';
  tags: TagSync[];
  /** Every version of the project, here and on the server, to name them. */
  versions: (Version & { id: string })[];
  onKeepMine: () => void;
  onUseServers: () => void;
}

export function TagsDialog(props: TagsDialogProps) {
  const initial: Choice = props.mode === 'push' ? 'keep' : 'server';
  const [choice, setChoice] = useState<Choice>(initial);
  const [wasOpen, setWasOpen] = useState(props.open);
  if (props.open !== wasOpen) {
    setWasOpen(props.open);
    if (props.open) setChoice(initial);
  }
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className="max-w-[560px]">
        <Body {...props} choice={choice} setChoice={setChoice} />
      </DialogContent>
    </Dialog>
  );
}

function VersionLine({
  label,
  version,
  id,
  note,
}: {
  label: string;
  version?: Version & { id: string };
  /** The version's ID when the page does not know it. */
  id?: string;
  note?: string;
}) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="w-11 shrink-0 text-muted-foreground text-xs">
        {label}
      </span>
      {version || id ? (
        <>
          {version ? (
            <span className="min-w-0 truncate font-medium text-foreground text-sm">
              {(version.description ?? '').trim()}
            </span>
          ) : null}
          <code className="shrink-0 font-mono text-muted-foreground text-xs">
            {shortId(version?.id ?? id ?? '')}
          </code>
          {note ? (
            <span className="shrink-0 text-muted-foreground text-xs">
              · {note}
            </span>
          ) : null}
        </>
      ) : (
        <span className="text-muted-foreground text-sm">{note}</span>
      )}
    </div>
  );
}

function Body({
  onOpenChange,
  mode,
  tags,
  versions,
  onKeepMine,
  onUseServers,
  choice,
  setChoice,
}: TagsDialogProps & { choice: Choice; setChoice: (choice: Choice) => void }) {
  const byId = new Map(versions.map((v) => [v.id, v]));
  const single = tags.length === 1 ? (tags[0].name ?? null) : null;
  const pushing = mode === 'push';
  const keepText = pushing
    ? `Your tags replace the server’s. Anyone who installs ${single ?? 'these tags'} gets your ${single ? 'version' : 'versions'}.`
    : 'Your tags stay on this machine. Your next push replaces the server’s.';
  const heading = tags.length === 1 ? '1 tag' : `${tags.length} tags`;
  return (
    <>
      <DialogHeader>
        <DialogTitle>Tags differ from the server</DialogTitle>
        <DialogDescription>
          These tags changed on the server since your last sync.
        </DialogDescription>
      </DialogHeader>
      <div className="flex min-w-0 flex-col gap-2">
        <span className="font-medium text-muted-foreground text-xs">
          {heading}
        </span>
        <ul
          aria-label={heading}
          // biome-ignore lint/a11y/noNoninteractiveTabindex: the list scrolls, and must be reachable by keyboard.
          tabIndex={0}
          className="max-h-[200px] divide-y divide-border overflow-y-auto rounded-md border border-border outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {tags.map((tag) => {
            const mine = tag.version_id ? byId.get(tag.version_id) : undefined;
            const theirs = tag.server_version_id
              ? byId.get(tag.server_version_id)
              : undefined;
            return (
              <li key={tag.name} className="flex items-start gap-3 px-3 py-2.5">
                <span className="w-[72px] shrink-0 pt-0.5">
                  <Badge variant="outline" className="max-w-full">
                    <span className="truncate">{tag.name}</span>
                  </Badge>
                </span>
                <div className="flex min-w-0 flex-1 flex-col gap-1">
                  <VersionLine
                    label="Server"
                    version={theirs}
                    id={tag.server_version_id || undefined}
                    note={
                      tag.server_version_id ? undefined : 'Not on the server'
                    }
                  />
                  <VersionLine
                    label="Yours"
                    version={mine}
                    id={tag.version_id || undefined}
                    note={
                      tag.version_id
                        ? mine && isUnpushed(mine)
                          ? 'Not pushed'
                          : undefined
                        : 'Removed'
                    }
                  />
                </div>
              </li>
            );
          })}
        </ul>
      </div>
      <div className="flex flex-col gap-2">
        <RadioCards<Choice>
          label="Which tags to keep"
          value={choice}
          onChange={setChoice}
          options={[
            { value: 'keep', label: 'Keep mine', description: keepText },
            {
              value: 'server',
              label: 'Use the server’s',
              description:
                'Your tag changes on this machine are undone. Versions don’t change.',
            },
          ]}
        />
        <p className="text-muted-foreground text-xs">
          To keep some of each, cancel and edit the tags on this machine.
        </p>
      </div>
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          onClick={() => {
            onOpenChange(false);
            if (choice === 'keep') onKeepMine();
            else onUseServers();
          }}
        >
          {choice === 'server'
            ? 'Use the server’s tags'
            : pushing
              ? 'Push my tags'
              : 'Keep mine'}
        </Button>
      </DialogFooter>
    </>
  );
}
