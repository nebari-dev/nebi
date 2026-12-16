import { Menu as MenuPrimitive } from '@base-ui/react/menu';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuPortal,
  DropdownMenuTrigger,
} from '@nebi/ui/components/ui/dropdown-menu';
import {
  isThemeMode,
  type ThemeMode,
} from '@nebi/ui/hooks/use-theme-preference';
import { cn } from '@nebi/ui/lib/utils';
import { Monitor, Moon, Sun } from 'lucide-react';

/** Classes of a header action that is a ghost menu trigger. */
export const headerActionTriggerClassName =
  'hover:bg-header-action-hover hover:no-underline focus-visible:ring-offset-0 active:bg-header-action-hover data-[popup-open]:bg-header-action-hover data-[popup-open]:no-underline';

const modes = [
  { value: 'light', label: 'Light', Icon: Sun },
  { value: 'dark', label: 'Dark', Icon: Moon },
  { value: 'system', label: 'System', Icon: Monitor },
] as const;

interface ThemeMenuProps {
  /** The theme the user chose. */
  themeMode: ThemeMode;
  /** Called with the theme the user picks. */
  onThemeModeChange: (mode: ThemeMode) => void;
}

/**
 * The top bar's Theme button: an icon-only ghost trigger showing the chosen
 * theme, and a menu titled "Theme" with Light, Dark and System as a radio
 * group, as in the prototype.
 */
export function ThemeMenu({ themeMode, onThemeModeChange }: ThemeMenuProps) {
  const current = modes.find((m) => m.value === themeMode) ?? modes[2];
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger
        variant="ghost"
        aria-label="Theme"
        className={cn('group w-8 px-0', headerActionTriggerClassName)}
      >
        <current.Icon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuPortal>
        <DropdownMenuContent align="end" className="w-[248px] p-2">
          <p className="px-1.5 pb-2 font-medium text-foreground text-sm">
            Theme
          </p>
          <MenuPrimitive.RadioGroup
            aria-label="Theme"
            value={themeMode}
            onValueChange={(value) => {
              if (isThemeMode(value)) onThemeModeChange(value);
            }}
            className="flex h-[34px] items-center gap-1 rounded-md bg-muted p-1"
          >
            {modes.map(({ value, label, Icon }) => (
              <MenuPrimitive.RadioItem
                key={value}
                value={value}
                aria-label={`${label} mode`}
                title={`${label} mode`}
                closeOnClick={false}
                className="flex h-auto flex-1 cursor-pointer items-center justify-center gap-1 rounded-sm border border-transparent px-1.5 py-0.5 font-medium text-muted-foreground-strong text-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-checked:border-border-strong data-checked:bg-card data-checked:text-foreground data-checked:shadow-[0_1px_3px_0_rgba(0,0,0,0.10)]"
              >
                <Icon className="h-4 w-4" aria-hidden="true" />
                <span>{label}</span>
              </MenuPrimitive.RadioItem>
            ))}
          </MenuPrimitive.RadioGroup>
        </DropdownMenuContent>
      </DropdownMenuPortal>
    </DropdownMenu>
  );
}
