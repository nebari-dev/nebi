import { headerActionTriggerClassName } from '@nebi/ui/components/theme-menu';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@nebi/ui/components/ui/dropdown-menu';
import { cn } from '@nebi/ui/lib/utils';
import { ChevronDown, LogOut } from 'lucide-react';

interface AccountMenuProps {
  /** The signed-in user's name. */
  username: string;
  /** Their email, when the sign-in provider gave one. */
  email?: string;
  /** A second line under the name, such as "Admin". */
  note?: string;
  /** Called when the user picks Sign out. */
  onSignOut: () => void;
}

/** Two letters for the avatar: the initials of the name's first two words. */
function initials(username: string): string {
  const words = username.split(/[\s._@-]+/).filter(Boolean);
  const letters =
    words.length > 1 ? `${words[0][0]}${words[1][0]}` : username.slice(0, 2);
  return letters.toUpperCase();
}

/**
 * The top bar's account menu, as in the Nebari app-header recipe: the
 * initials, the name and a chevron as the trigger, and a menu with who is
 * signed in and Sign out.
 */
export function AccountMenu({
  username,
  email,
  note,
  onSignOut,
}: AccountMenuProps) {
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger
        variant="ghost"
        aria-label={`Account menu, signed in as ${username}`}
        className={cn('h-8 gap-1.5 px-2', headerActionTriggerClassName)}
      >
        <span
          aria-hidden="true"
          className="flex size-6 shrink-0 items-center justify-center rounded-full bg-primary font-semibold text-[10px] text-primary-foreground"
        >
          {initials(username)}
        </span>
        <span className="max-w-48 truncate">{username}</span>
        <ChevronDown aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuPortal>
        <DropdownMenuContent align="end" className="w-[248px] p-2">
          <div className="px-1.5 pb-2">
            <p className="text-muted-foreground text-xs">Signed in as</p>
            <p className="truncate font-medium text-foreground text-sm">
              {username}
            </p>
            {email ? (
              <p className="truncate text-muted-foreground text-xs">{email}</p>
            ) : null}
            {note ? (
              <p className="text-muted-foreground text-xs">{note}</p>
            ) : null}
          </div>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            className="leading-5 text-sign-out-foreground data-[highlighted]:text-sign-out-foreground"
            onClick={onSignOut}
          >
            <LogOut className="size-4 shrink-0" aria-hidden="true" />
            Sign out
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenuPortal>
    </DropdownMenu>
  );
}
