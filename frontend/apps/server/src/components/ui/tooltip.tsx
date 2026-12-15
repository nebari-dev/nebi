// Should move to packages/ui: the prototype's Tooltip (the @nebari
// registry's), which packages/ui does not have yet. Same classes as the
// prototype's build.
import { Tooltip as TooltipPrimitive } from '@base-ui/react/tooltip';
import { cn } from '@nebi/ui/lib/utils';
import {
  type ComponentProps,
  createContext,
  type ReactNode,
  useContext,
  useId,
} from 'react';

const TooltipContext = createContext<{ contentId: string } | null>(null);

type TooltipProps = ComponentProps<typeof TooltipPrimitive.Root> & {
  children?: ReactNode;
};

/** A tooltip: its trigger and its content. */
function Tooltip({ children, ...props }: TooltipProps) {
  const id = useId();
  return (
    <TooltipContext.Provider value={{ contentId: `${id}-tooltip` }}>
      <TooltipPrimitive.Root {...props}>{children}</TooltipPrimitive.Root>
    </TooltipContext.Provider>
  );
}

/** What the tooltip is about; it is described by the tooltip's text. */
function TooltipTrigger({
  'aria-describedby': describedBy,
  ...props
}: ComponentProps<typeof TooltipPrimitive.Trigger>) {
  const context = useContext(TooltipContext);
  const ids = [describedBy, context?.contentId].filter(Boolean).join(' ');
  return (
    <TooltipPrimitive.Trigger
      aria-describedby={ids || undefined}
      data-slot="tooltip-trigger"
      {...props}
    />
  );
}

type TooltipContentProps = ComponentProps<typeof TooltipPrimitive.Popup> &
  Pick<
    ComponentProps<typeof TooltipPrimitive.Positioner>,
    'side' | 'sideOffset' | 'align' | 'alignOffset'
  >;

/** The tooltip's text, in a dark bubble with an arrow. */
function TooltipContent({
  className,
  side = 'top',
  sideOffset = 8,
  align = 'center',
  alignOffset = 0,
  children,
  ...props
}: TooltipContentProps) {
  const context = useContext(TooltipContext);
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Positioner
        align={align}
        alignOffset={alignOffset}
        side={side}
        sideOffset={sideOffset}
        className="isolate z-50 pointer-events-auto"
      >
        <TooltipPrimitive.Popup
          {...props}
          data-slot="tooltip-content"
          id={context?.contentId}
          role="tooltip"
          className={(state) =>
            cn(
              'pointer-events-auto relative z-50 w-max max-w-xs origin-(--transform-origin) rounded-sm bg-foreground px-2.5 py-1.5 text-background text-xs leading-4 shadow-md outline-none data-[starting-style]:scale-95 data-[starting-style]:opacity-0 data-[ending-style]:scale-95 data-[ending-style]:opacity-0 motion-safe:transition-[opacity,transform] motion-safe:duration-(--duration-fast) motion-safe:ease-(--ease-emphasized)',
              typeof className === 'function' ? className(state) : className,
            )
          }
        >
          {children}
          <TooltipPrimitive.Arrow
            data-slot="tooltip-arrow"
            className="pointer-events-none z-50 size-2.5 rotate-45 bg-foreground data-[side=bottom]:bottom-full data-[side=bottom]:translate-y-1/2 data-[side=left]:left-full data-[side=left]:-translate-x-1/2 data-[side=right]:right-full data-[side=right]:translate-x-1/2 data-[side=top]:top-full data-[side=top]:-translate-y-1/2"
          />
        </TooltipPrimitive.Popup>
      </TooltipPrimitive.Positioner>
    </TooltipPrimitive.Portal>
  );
}

export { Tooltip, TooltipContent, TooltipTrigger };
