// The share dialog both apps use (https://github.com/nebari-dev/nebi/issues/742,
// assumption 34), built from the prototype's: "Share <project>", a field to
// add people or groups with the role to give, and "Who has access" with a
// role menu and "Remove access" on each row. Presentational only: the shares,
// the search results and whether the viewer can manage come in as props, and
// every change goes out as an event. It calls no API and reads no store.
import { Avatar as AvatarPrimitive } from '@base-ui/react/avatar';
import { Menu as MenuPrimitive } from '@base-ui/react/menu';
import {
  Alert,
  AlertAction,
  AlertDescription,
  AlertTitle,
} from '@nebi/ui/components/ui/alert';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from '@nebi/ui/components/ui/combobox';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
  DropdownMenuSeparator,
} from '@nebi/ui/components/ui/dropdown-menu';
import { Skeleton } from '@nebi/ui/components/ui/skeleton';
import { ROLE_DESCRIPTIONS, ROLE_LABELS, type Role } from '@nebi/ui/lib/roles';
import {
  isLastOwner,
  ROLES,
  type ShareEntry,
  type ShareSubject,
  sameSubject,
  subjectInitials,
  subjectLabel,
} from '@nebi/ui/lib/sharing';
import { cn } from '@nebi/ui/lib/utils';
import { ChevronDown, CircleAlert } from 'lucide-react';
import {
  type KeyboardEvent,
  type ReactNode,
  type Ref,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from 'react';

/** The people-and-groups search, as the app runs it for the typed text. */
export interface SubjectSearchState {
  /** The users and the groups that match, users first. Shares already given are left out by the dialog. */
  results: ShareSubject[];
  /** A search for the typed text is on its way. */
  loading: boolean;
  /** Why the search failed, in words for the user. */
  error?: string | null;
}

export interface ShareDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The project's name, for the title: "Share <name>". */
  projectName: string;
  /**
   * Who has access, users first, then groups, each by name, as the server
   * lists them. Undefined while the list loads.
   */
  shares: ShareEntry[] | undefined;
  /** Why the list could not be read, in words for the user. */
  loadError?: string | null;
  /** Reads the list again after loadError. */
  onRetry?: () => void;
  /**
   * Whether the viewer may give, change and remove access: an owner of the
   * project or a server admin. Anyone else sees the list read-only and may
   * only remove their own share.
   */
  canManage: boolean;
  /** The viewer's user ID: their row reads "(you)" and can always be removed. */
  viewerId?: string;
  /** Called with the text typed in "Add people or groups", to search with. */
  onSearchChange: (query: string) => void;
  /** The search's results for the typed text. */
  search: SubjectSearchState;
  /**
   * Gives the subject the role. The returned promise settles when the write
   * does: the field is cleared when it resolves, and when it rejects the
   * rejection's message is shown under the field.
   */
  onGive: (subject: ShareSubject, role: Role) => Promise<unknown>;
  /** Changes a share's role; a rejection's message shows on its row. */
  onChangeRole: (
    subject: ShareSubject,
    role: Role,
    previous: Role,
  ) => Promise<unknown>;
  /** Removes a share; a rejection's message shows on its row. */
  onRemove: (subject: ShareSubject, previous: Role) => Promise<unknown>;
}

const NO_MATCH = 'No one by that name has signed in to this server.';
const FAILED = 'Something went wrong. Try again.';
/**
 * The first suggestion is highlighted, as in the prototype, also when the
 * matches arrive after the typing: autoHighlight={true} only highlights on
 * a change of the text. Combobox.Root passes 'always' on to the combobox it
 * wraps, which documents it, but does not type it.
 */
const ALWAYS_HIGHLIGHT = { autoHighlight: 'always' } as unknown as {
  autoHighlight: boolean;
};
/** The toasts' region, which packages/ui's Toaster renders. */
const TOASTS = '[data-slot="toast-viewport"]';

function messageOf(error: unknown): string {
  return error instanceof Error && error.message ? error.message : FAILED;
}

function keyOf(subject: ShareSubject): string {
  return `${subject.kind}:${subject.id}`;
}

/** The prototype's avatar: initials in a muted circle. Decorative. */
function SubjectAvatar({
  subject,
  className,
}: {
  subject: ShareSubject;
  className?: string;
}) {
  return (
    <AvatarPrimitive.Root
      data-slot="avatar"
      aria-hidden="true"
      className={cn(
        'relative flex size-5 shrink-0 select-none overflow-hidden rounded-full border border-border bg-muted',
        className,
      )}
    >
      <AvatarPrimitive.Fallback
        data-slot="avatar-fallback"
        className="flex size-full items-center justify-center font-medium text-[inherit] text-muted-foreground-strong leading-4"
      >
        {subjectInitials(subject)}
      </AvatarPrimitive.Fallback>
    </AvatarPrimitive.Root>
  );
}

interface RoleMenuProps {
  /** The role the trigger shows and the menu checks. */
  value: Role;
  /** The trigger's accessible name, before ": <role>". */
  label: string;
  variant: 'outline' | 'ghost';
  /** Picks a role; left out, the menu offers no role (only Remove access). */
  onChange?: (role: Role) => void;
  /** Adds "Remove access" under the roles. */
  onRemove?: () => void;
  pending?: boolean;
  /** The trigger, for focus to come back to when a removal fails. */
  triggerRef?: Ref<HTMLButtonElement>;
}

/**
 * The role button and its menu: each role with what it allows, the current
 * one checked, and "Remove access" for a share. Owner goes to a group as to
 * a user (assumption 3), so no role is disabled. As in the prototype, the
 * menu stays open after a role is picked.
 */
function RoleMenu({
  value,
  label,
  variant,
  onChange,
  onRemove,
  pending = false,
  triggerRef,
}: RoleMenuProps) {
  // Remove access takes the row, and this trigger, away: focus is not
  // handed back to it, the dialog moves it on (or back, on a refusal).
  const removing = useRef(false);
  return (
    <DropdownMenu
      onOpenChange={(open) => {
        if (open) removing.current = false;
      }}
    >
      <MenuPrimitive.Trigger
        ref={triggerRef}
        render={
          <Button
            variant={variant}
            size={variant === 'ghost' ? 'sm' : 'default'}
            loading={pending}
            className="shrink-0 justify-between gap-2"
          />
        }
        aria-label={`${label}: ${ROLE_LABELS[value]}`}
      >
        {ROLE_LABELS[value]}
        {/* size-4 as in the prototype: the small button would draw 3.5. */}
        <ChevronDown aria-hidden="true" className="size-4" />
      </MenuPrimitive.Trigger>
      <DropdownMenuPortal>
        <DropdownMenuContent
          align="end"
          className="w-[280px]"
          aria-label={`${label}: ${ROLE_LABELS[value]}`}
          finalFocus={() => !removing.current}
        >
          {onChange
            ? ROLES.map((role) => (
                <DropdownMenuCheckboxItem
                  key={role}
                  checked={value === role}
                  onCheckedChange={() => onChange(role)}
                  className="group/role items-start"
                >
                  <span className="flex flex-col gap-0.5">
                    <span>{ROLE_LABELS[role]}</span>
                    {/* On the highlighted item's background the muted text
                        is under 4.5:1; the stronger one is not. */}
                    <span className="text-muted-foreground text-xs group-data-highlighted/role:text-muted-foreground-strong">
                      {ROLE_DESCRIPTIONS[role]}
                    </span>
                  </span>
                </DropdownMenuCheckboxItem>
              ))
            : null}
          {onRemove ? (
            <>
              {onChange ? <DropdownMenuSeparator /> : null}
              <DropdownMenuItem
                variant="destructive"
                onClick={() => {
                  removing.current = true;
                  onRemove();
                }}
              >
                Remove access
              </DropdownMenuItem>
            </>
          ) : null}
        </DropdownMenuContent>
      </DropdownMenuPortal>
    </DropdownMenu>
  );
}

/** The list's look while it loads: rows of muted shapes. */
function LoadingRows() {
  return [0, 1, 2].map((row) => (
    <li
      key={row}
      aria-hidden="true"
      className="flex min-h-10 items-center gap-3"
    >
      <Skeleton shape="circle" className="size-8" />
      <Skeleton className="w-32" />
    </li>
  ));
}

/**
 * The share dialog of a project, as the prototype has it. An owner or an
 * admin (`canManage`) adds people or groups with a role, changes each
 * share's role and removes it; the project's last owner has no menu, as a
 * project always keeps one. Anyone else sees who has access, read-only, and
 * may remove only their own share.
 */
export function ShareDialog({
  open,
  onOpenChange,
  projectName,
  shares,
  loadError,
  onRetry,
  canManage,
  viewerId,
  onSearchChange,
  search,
  onGive,
  onChangeRole,
  onRemove,
}: ShareDialogProps) {
  const fieldId = useId();
  const headingId = useId();
  const [query, setQuery] = useState('');
  const [picked, setPicked] = useState<ShareSubject | null>(null);
  const [role, setRole] = useState<Role>('view');
  const [suggesting, setSuggesting] = useState(false);
  const [adding, setAdding] = useState(false);
  const [addError, setAddError] = useState<string | null>(null);
  const [pendingRows, setPendingRows] = useState<ReadonlySet<string>>(
    () => new Set(),
  );
  const [rowErrors, setRowErrors] = useState<ReadonlyMap<string, string>>(
    () => new Map(),
  );
  const inputRef = useRef<HTMLInputElement>(null);
  const doneRef = useRef<HTMLButtonElement>(null);
  const triggers = useRef(new Map<string, HTMLButtonElement>());
  // The row whose removal should move focus on once the row is gone.
  const removedRef = useRef<string | null>(null);

  // Each opening starts afresh, as the prototype's does.
  useEffect(() => {
    if (open) return;
    setQuery('');
    setPicked(null);
    setRole('view');
    setSuggesting(false);
    setAddError(null);
    setRowErrors(new Map());
  }, [open]);

  // A removed row takes its menu's trigger with it: once the row is gone,
  // focus goes to the field to add someone, or to Done for a viewer who
  // cannot.
  const sharesRef = useRef(shares);
  sharesRef.current = shares;
  const moveFocusIfGone = (key: string) => {
    if (removedRef.current !== key) return;
    if (sharesRef.current?.some((s) => keyOf(s.subject) === key)) return;
    removedRef.current = null;
    (inputRef.current ?? doneRef.current)?.focus();
  };
  useEffect(() => {
    if (removedRef.current) moveFocusIfGone(removedRef.current);
  });

  const suggestions = useMemo(
    () =>
      search.results.filter(
        (subject) => !shares?.some((s) => sameSubject(s.subject, subject)),
      ),
    [search.results, shares],
  );

  const trimmed = query.trim();
  let emptyText: string | null = null;
  if (trimmed) {
    if (search.loading) emptyText = 'Searching…';
    else if (search.error) emptyText = search.error;
    else emptyText = NO_MATCH;
  }

  const setRowPending = (key: string, pending: boolean) =>
    setPendingRows((rows) => {
      const next = new Set(rows);
      if (pending) next.add(key);
      else next.delete(key);
      return next;
    });
  const setRowError = (key: string, error: string | null) =>
    setRowErrors((errors) => {
      const next = new Map(errors);
      if (error) next.set(key, error);
      else next.delete(key);
      return next;
    });

  const typed = (text: string) => {
    setQuery(text);
    setAddError(null);
    if (picked && text !== subjectLabel(picked)) setPicked(null);
    setSuggesting(text.trim() !== '');
    onSearchChange(text);
  };

  const pick = (subject: ShareSubject | null) => {
    setPicked(subject);
    setAddError(null);
    if (subject) {
      setQuery(subjectLabel(subject));
      setSuggesting(false);
    }
  };

  const give = async () => {
    if (!picked || adding) return;
    setAdding(true);
    setAddError(null);
    try {
      await onGive(picked, role);
      setPicked(null);
      setQuery('');
      onSearchChange('');
      inputRef.current?.focus();
    } catch (error) {
      setAddError(messageOf(error));
    } finally {
      setAdding(false);
    }
  };

  const run = async (
    subject: ShareSubject,
    write: () => Promise<unknown>,
    removing: boolean,
  ) => {
    const key = keyOf(subject);
    setRowPending(key, true);
    setRowError(key, null);
    try {
      await write();
      if (removing) {
        removedRef.current = key;
        moveFocusIfGone(key);
      }
    } catch (error) {
      setRowError(key, messageOf(error));
      if (removing) triggers.current.get(key)?.focus();
    } finally {
      setRowPending(key, false);
    }
  };

  const onFieldKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Enter' && picked) {
      event.preventDefault();
      void give();
    }
  };

  const row = (entry: ShareEntry, all: ShareEntry[]) => {
    const { subject } = entry;
    const key = keyOf(subject);
    const mine = subject.kind === 'user' && subject.id === viewerId;
    const name = subjectLabel(subject);
    const fixed = isLastOwner(entry, all);
    const error = rowErrors.get(key);
    const remove = () =>
      void run(subject, () => onRemove(subject, entry.role), true);
    let control: ReactNode;
    if (fixed || (!canManage && !mine)) {
      control = (
        <span className="text-muted-foreground text-sm">
          {ROLE_LABELS[entry.role]}
        </span>
      );
    } else {
      control = (
        <RoleMenu
          value={entry.role}
          label={`Access for ${name}`}
          variant="ghost"
          pending={pendingRows.has(key)}
          triggerRef={(element) => {
            if (element) triggers.current.set(key, element);
            else triggers.current.delete(key);
          }}
          onChange={
            canManage
              ? (next) => {
                  if (next === entry.role) return;
                  void run(
                    subject,
                    () => onChangeRole(subject, next, entry.role),
                    false,
                  );
                }
              : undefined
          }
          onRemove={remove}
        />
      );
    }
    return (
      <li key={key} className="flex min-h-10 items-center gap-3">
        <SubjectAvatar subject={subject} className="size-8 text-xs" />
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-foreground text-sm">
            {name}
            {mine ? ' (you)' : null}
          </span>
          {/* The spaces are not drawn in a flex column; they keep the
              words apart for a screen reader. */}
          {subject.kind === 'group' ? (
            <>
              {' '}
              <span className="truncate text-muted-foreground text-sm">
                Group
              </span>
            </>
          ) : null}
          {error ? (
            <>
              {' '}
              <span
                role="alert"
                className="text-destructive-foreground text-xs"
              >
                {error}
              </span>
            </>
          ) : null}
        </div>{' '}
        {control}
      </li>
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next, details) => {
        // A press on a toast, such as its Undo, is not a press outside the
        // dialog: it stays open.
        const target = details.event?.target;
        if (
          !next &&
          details.reason === 'outside-press' &&
          target instanceof Element &&
          target.closest(TOASTS)
        ) {
          details.cancel();
          return;
        }
        onOpenChange(next);
      }}
    >
      {/* Under the toasts, as in the prototype, so a change's Undo can be
          reached while the dialog is open. */}
      <DialogContent
        className="max-w-[520px]"
        overlayClassName="z-40"
        viewportClassName="z-40"
      >
        <DialogHeader>
          <DialogTitle>Share {projectName}</DialogTitle>
          <DialogDescription>
            {canManage
              ? 'People and groups you add can open this project on the server.'
              : 'Only owners and server admins can change who has access.'}
          </DialogDescription>
        </DialogHeader>
        {canManage ? (
          <div className="grid gap-1.5">
            <label
              htmlFor={fieldId}
              className="font-medium text-foreground text-sm"
            >
              Add people or groups
            </label>
            <div className="flex gap-2">
              <Combobox<ShareSubject>
                items={suggestions}
                filter={null}
                {...ALWAYS_HIGHLIGHT}
                value={picked}
                onValueChange={(subject) => pick(subject)}
                inputValue={query}
                onInputValueChange={(text, details) => {
                  // Only typing changes the field: picking a suggestion
                  // writes its name in pick(), and leaving the field keeps
                  // what was typed.
                  if (
                    details.reason === 'input-change' ||
                    details.reason === 'input-clear'
                  ) {
                    typed(text);
                  }
                }}
                open={suggesting && trimmed !== ''}
                onOpenChange={setSuggesting}
                itemToStringLabel={subjectLabel}
                isItemEqualToValue={sameSubject}
              >
                <ComboboxInput
                  ref={inputRef}
                  id={fieldId}
                  aria-label="Add people or groups"
                  placeholder="Search people or groups"
                  fieldClassName="flex-1 [&_[data-slot=combobox-trigger]]:hidden"
                  onKeyDown={onFieldKeyDown}
                  aria-invalid={addError ? true : undefined}
                  aria-describedby={addError ? `${fieldId}-error` : undefined}
                />
                <ComboboxContent>
                  <ComboboxEmpty>{emptyText}</ComboboxEmpty>
                  <ComboboxList>
                    {(subject: ShareSubject) => (
                      <ComboboxItem key={keyOf(subject)} value={subject}>
                        <span className="flex min-w-0 items-center gap-2">
                          <SubjectAvatar
                            subject={subject}
                            className="size-5 text-[10px]"
                          />
                          <span className="font-medium text-foreground">
                            {subjectLabel(subject)}
                          </span>
                          {subject.kind === 'group' ? (
                            <>
                              {' '}
                              <span className="truncate text-muted-foreground">
                                Group
                              </span>
                            </>
                          ) : null}
                        </span>
                      </ComboboxItem>
                    )}
                  </ComboboxList>
                </ComboboxContent>
              </Combobox>
              <RoleMenu
                value={role}
                label="Role for who you add"
                variant="outline"
                onChange={setRole}
              />
              <Button
                onClick={() => void give()}
                disabled={!picked}
                loading={adding}
              >
                Share
              </Button>
            </div>
            {addError ? (
              <p
                id={`${fieldId}-error`}
                role="alert"
                className="text-destructive-foreground text-sm"
              >
                {addError}
              </p>
            ) : null}
          </div>
        ) : null}
        <section className="grid gap-2" aria-labelledby={headingId}>
          <h3 id={headingId} className="font-medium text-foreground text-sm">
            Who has access
          </h3>
          {loadError ? (
            <Alert variant="destructive">
              <CircleAlert aria-hidden="true" />
              <AlertTitle>Couldn’t load who has access</AlertTitle>
              <AlertDescription>{loadError}</AlertDescription>
              {onRetry ? (
                <AlertAction>
                  <Button size="sm" variant="outline" onClick={onRetry}>
                    Try again
                  </Button>
                </AlertAction>
              ) : null}
            </Alert>
          ) : (
            <ul
              className="grid max-h-[280px] gap-3 overflow-y-auto pr-2"
              aria-busy={shares === undefined || undefined}
            >
              {shares === undefined ? (
                <LoadingRows />
              ) : (
                shares.map((entry) => row(entry, shares))
              )}
            </ul>
          )}
          {shares === undefined && !loadError ? (
            <p role="status" className="sr-only">
              Loading who has access
            </p>
          ) : null}
        </section>
        <DialogFooter>
          <DialogClose render={<Button ref={doneRef} />}>Done</DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
