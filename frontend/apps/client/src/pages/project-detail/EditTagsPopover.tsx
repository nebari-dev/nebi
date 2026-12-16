// "Edit tags" next to a version's tags (screens/c54-edit-tags--open,
// c55-edit-tags-new-tag): a popover with "Find or add a tag…", the
// version's tags pressed and the project's other tags with the version
// each is on, then "Add tag “x”". Once something is typed, Up and Down move
// through the options and Enter takes the active one, as in the prototype.
// Each press is one write
// and no job (assumption 35 of https://github.com/nebari-dev/nebi/issues/740):
// a pressed tag is deleted from this version (DELETE with version_id, so a
// tag moved meanwhile is left alone), another version's tag is moved here
// (PUT with move, from the option that names where it is), and a new name
// is put here (PUT). latest is not offered: it always marks the newest
// version.
import { Popover } from '@base-ui/react/popover';
import { Button } from '@nebi/ui/components/ui/button';
import { Input } from '@nebi/ui/components/ui/input';
import { VersionName } from '@nebi/ui/components/version-name';
import { Check, Pencil } from 'lucide-react';
import { useState } from 'react';
import { errorText } from '@/lib/errors';
import { useTagWrites } from './hooks';
import { editableTags, type PageVersion, projectTags } from './model';

interface EditTagsPopoverProps {
  projectId: string;
  version: PageVersion;
  versions: PageVersion[];
}

type Option =
  | { kind: 'tag'; tag: string; checked: boolean; on?: PageVersion }
  | { kind: 'add'; tag: string };

const OPTION =
  'flex w-full cursor-default items-center gap-2 rounded-md px-1.5 py-1 text-left text-sm outline-hidden select-none hover:bg-muted focus-visible:bg-muted focus-visible:ring-2 focus-visible:ring-ring data-[active]:bg-muted disabled:opacity-60';

export function EditTagsPopover({
  projectId,
  version,
  versions,
}: EditTagsPopoverProps) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const { put, remove } = useTagWrites(projectId);
  const pending = put.isPending || remove.isPending;
  const inputId = `edit-tags-${version.id}`;

  const mine = editableTags(version);
  const typed = query.trim();
  const q = typed.toLowerCase();
  const known = new Map<string, PageVersion | undefined>();
  for (const tag of mine) known.set(tag, undefined);
  for (const t of projectTags(versions)) {
    if (!known.has(t.name)) known.set(t.name, t.version);
  }
  const tagOptions: Option[] = [...known.entries()]
    .map(([tag, on]) => ({
      kind: 'tag' as const,
      tag,
      checked: mine.includes(tag),
      on,
    }))
    .filter((o) => !q || o.tag.toLowerCase().includes(q))
    .sort(
      (a, b) =>
        Number(b.checked) - Number(a.checked) || a.tag.localeCompare(b.tag),
    );
  const reserved =
    typed === 'latest' ? 'latest always marks the newest version.' : null;
  const canAdd = typed !== '' && !reserved && !known.has(typed);
  const options: Option[] = [
    ...tagOptions,
    ...(canAdd ? [{ kind: 'add' as const, tag: typed }] : []),
  ];
  const current = Math.min(active, options.length - 1);
  const writeError = put.error ?? remove.error;
  const message = reserved ?? (writeError ? errorText(writeError) : null);

  const choose = (option: Option) => {
    put.reset();
    remove.reset();
    const done = {
      onSuccess: () => {
        setQuery('');
        setActive(0);
      },
    };
    if (option.kind === 'add') {
      put.mutate({ tag: option.tag, versionId: version.id }, done);
    } else if (option.checked) {
      remove.mutate({ tag: option.tag, versionId: version.id }, done);
    } else {
      put.mutate(
        { tag: option.tag, versionId: version.id, move: !!option.on },
        done,
      );
    }
  };

  return (
    <Popover.Root
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setQuery('');
          setActive(0);
          put.reset();
          remove.reset();
        }
        setOpen(next);
      }}
    >
      <Popover.Trigger render={<Button variant="outline" size="xs" />}>
        <Pencil aria-hidden="true" />
        Edit tags
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner
          side="bottom"
          align="start"
          sideOffset={6}
          className="isolate z-50"
        >
          <Popover.Popup
            aria-label="Edit tags"
            initialFocus={() => document.getElementById(inputId)}
            className="flex w-80 origin-(--transform-origin) flex-col gap-1 rounded-lg bg-popover p-1 text-popover-foreground shadow-md outline-none ring-1 ring-foreground/10 data-[ending-style]:translate-y-1 data-[starting-style]:translate-y-1 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-safe:transition-[opacity,transform] motion-safe:duration-(--duration-base) motion-safe:ease-(--ease-emphasized)"
          >
            <Input
              id={inputId}
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setActive(0);
              }}
              placeholder="Find or add a tag…"
              aria-label="Find or add a tag"
              aria-invalid={message ? true : undefined}
              aria-describedby={message ? `${inputId}-error` : undefined}
              onKeyDown={(e) => {
                // With nothing typed no option is shown as active, so the
                // keys take none: Enter would otherwise delete or move the
                // first tag listed.
                if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                  e.preventDefault();
                  if (typed && options.length) {
                    const step = e.key === 'ArrowDown' ? 1 : -1;
                    setActive(
                      (current + step + options.length) % options.length,
                    );
                  }
                } else if (e.key === 'Enter') {
                  e.preventDefault();
                  const option = typed ? options[current] : undefined;
                  if (option && !pending) choose(option);
                }
              }}
            />
            {options.length > 0 ? (
              <fieldset
                aria-label="Tags"
                className="m-0 flex max-h-60 min-w-0 flex-col overflow-y-auto border-0 p-0"
              >
                {options.map((option, i) => (
                  <button
                    key={`${option.kind}-${option.tag}`}
                    type="button"
                    aria-pressed={
                      option.kind === 'tag' ? option.checked : undefined
                    }
                    data-active={typed && i === current ? '' : undefined}
                    disabled={pending}
                    onClick={() => choose(option)}
                    onMouseEnter={() => setActive(i)}
                    className={OPTION}
                  >
                    {option.kind === 'tag' ? (
                      <>
                        <span className="flex min-w-0 flex-1 items-baseline gap-2">
                          <span className="shrink-0 font-medium text-foreground">
                            {option.tag}
                          </span>
                          {!option.checked && option.on ? (
                            <span className="flex min-w-0 items-baseline gap-1 text-muted-foreground">
                              <span className="shrink-0">on</span>
                              <VersionName
                                version={option.on}
                                truncate
                                className="font-normal"
                              />
                            </span>
                          ) : null}
                        </span>
                        <span className="flex size-4 shrink-0 items-center justify-center">
                          {option.checked ? (
                            <Check aria-hidden="true" className="size-4" />
                          ) : null}
                        </span>
                      </>
                    ) : (
                      <span className="min-w-0 truncate">
                        Add tag “<span className="font-mono">{option.tag}</span>
                        ”
                      </span>
                    )}
                  </button>
                ))}
              </fieldset>
            ) : null}
            {message ? (
              <p
                id={`${inputId}-error`}
                role="alert"
                className="px-1.5 py-1 text-destructive-foreground text-xs"
              >
                {message}
              </p>
            ) : null}
            {options.length === 0 && !message ? (
              <p className="px-1.5 py-1 text-muted-foreground text-sm">
                No tags yet. Type a name to add one.
              </p>
            ) : null}
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}
