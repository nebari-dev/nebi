import nebiMark from '@nebi/ui/assets/nebi-mark.svg';
import { ThemeMenu } from '@nebi/ui/components/theme-menu';
import { Badge } from '@nebi/ui/components/ui/badge';
import {
  MenuBarActions,
  MenuBarBrand,
  MenuBarNav,
  NavigationMenu,
  NavLink,
} from '@nebi/ui/components/ui/navigation-menu';
import { useTheme } from '@nebi/ui/hooks/theme-provider';
import { ExternalLink, Server } from 'lucide-react';
import type { ReactNode } from 'react';
import { Link, useHref, useLocation, useNavigate } from 'react-router-dom';

export const DOCS_URL = 'https://github.com/nebari-dev/nebi';

const navLinkClassName = 'h-full rounded-none';

interface AppHeaderProps {
  /** The account menu, or nothing before sign-in. */
  account?: ReactNode;
  /** Whether to show the navigation (not on the sign-in screen). */
  showNav?: boolean;
}

/**
 * The server UI's top bar, as the prototype's "Server UI (administrative,
 * share only)" screen has it: the brand, "Server projects" and "Docs", the
 * server's host, and the Theme menu. The account menu sits before Theme.
 */
export function AppHeader({ account, showNav = true }: AppHeaderProps) {
  const { themeMode, setThemeMode } = useTheme();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const homeHref = useHref('/projects');
  return (
    <NavigationMenu className="h-14 justify-between border-border bg-header pl-4 text-header-foreground">
      <MenuBarBrand
        aria-label="Nebi server home"
        href={homeHref}
        onClick={(event) => {
          if (event.metaKey || event.ctrlKey || event.shiftKey) return;
          event.preventDefault();
          navigate('/projects');
        }}
      >
        <img alt="" className="h-8 w-auto" src={nebiMark} />
        <span className="font-bold text-[21px] text-foreground tracking-tight">
          Nebi
        </span>
      </MenuBarBrand>
      <MenuBarNav className="self-stretch">
        {showNav ? (
          <>
            <NavLink
              // The list is the only page (742, assumption 42): any other
              // path is not found, and its link leads back to the list.
              active={pathname === '/projects'}
              className={navLinkClassName}
              icon={<Server aria-hidden="true" />}
              render={<Link to="/projects" />}
            >
              Server projects
            </NavLink>
            <NavLink
              className={navLinkClassName}
              render={<a href={DOCS_URL} target="_blank" rel="noreferrer" />}
            >
              <span className="inline-flex items-center gap-1.5">
                Docs
                <ExternalLink className="size-4" aria-hidden="true" />
                <span className="sr-only">(opens in a new tab)</span>
              </span>
            </NavLink>
          </>
        ) : null}
      </MenuBarNav>
      <MenuBarActions className="gap-2">
        <Badge
          variant="outline"
          className="border-border bg-background font-medium text-foreground"
        >
          <Server aria-hidden="true" />
          {window.location.host}
        </Badge>
        {account}
        <ThemeMenu themeMode={themeMode} onThemeModeChange={setThemeMode} />
      </MenuBarActions>
    </NavigationMenu>
  );
}
