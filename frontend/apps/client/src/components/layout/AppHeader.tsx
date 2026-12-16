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
import { cn } from '@nebi/ui/lib/utils';
import { BookOpen, Boxes, Computer, Package, Server } from 'lucide-react';
import { Link, useHref, useLocation, useNavigate } from 'react-router-dom';
import { useServerStatus } from '@/hooks/useServer';
import { HelpMenu } from './HelpMenu';

const navLinkClassName = 'h-full rounded-none';
// The underline of the current area on a page below its list (a project,
// a job), where the link is not the current page and stays a link.
const areaUnderline =
  "after:absolute after:right-2 after:bottom-0 after:left-2 after:h-0.5 after:bg-primary after:content-['']";

const areas = [
  { to: '/projects', label: 'Projects', Icon: Boxes },
  { to: '/server', label: 'Server', Icon: Computer },
  { to: '/registries', label: 'Registries', Icon: Package },
  { to: '/jobs', label: 'Jobs', Icon: BookOpen },
] as const;

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/**
 * The top bar, as the prototype has it: the Nebi mark and wordmark,
 * Projects, Server, Registries and Jobs, then the server pill (only while
 * connected), Help and Theme.
 */
export function AppHeader() {
  const { themeMode, setThemeMode } = useTheme();
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const homeHref = useHref('/projects');
  const server = useServerStatus();
  const connection = server.data?.connection;

  return (
    <NavigationMenu className="h-14 gap-3 border-border bg-header pl-4 text-header-foreground">
      <MenuBarBrand
        aria-label="Nebi home"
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
        {areas.map(({ to, label, Icon }) => (
          <NavLink
            key={to}
            active={pathname === to}
            icon={<Icon />}
            render={<Link to={to} />}
            className={cn(
              navLinkClassName,
              pathname.startsWith(`${to}/`) && areaUnderline,
            )}
          >
            {label}
          </NavLink>
        ))}
      </MenuBarNav>
      <MenuBarActions className="gap-2">
        {connection?.url ? (
          <Badge
            variant="outline"
            className="border-border font-medium text-foreground"
            render={
              <Link
                to="/server"
                aria-label={`Connected to ${hostOf(connection.url)}. Open the Server page`}
              />
            }
          >
            <Server aria-hidden="true" />
            {hostOf(connection.url)}
          </Badge>
        ) : null}
        <HelpMenu />
        <ThemeMenu themeMode={themeMode} onThemeModeChange={setThemeMode} />
      </MenuBarActions>
    </NavigationMenu>
  );
}
