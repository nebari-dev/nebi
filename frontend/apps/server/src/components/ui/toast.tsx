// Should move to packages/ui: the prototype's toasts (the @nebari registry's
// Toast on Base UI), which packages/ui does not have yet. The prototype's
// classes: a stack at the bottom right, in a region named "Notifications".
import { Toast as ToastPrimitive } from '@base-ui/react/toast';
import { Button } from '@nebi/ui/components/ui/button';
import { cn } from '@nebi/ui/lib/utils';
import { CircleAlert, CircleCheck, Info, X } from 'lucide-react';
import type { ReactNode } from 'react';

import type { ToastVariant } from './use-toast';

const ROOT_CLASSES = cn(
  'group/toast pointer-events-auto absolute right-0 bottom-0 z-[calc(1000-var(--toast-index))] h-(--height) w-full origin-bottom rounded-md border border-border bg-popover text-popover-foreground shadow-lg will-change-transform outline-none select-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background',
  '[--gap:0.75rem] [--height:var(--toast-frontmost-height,var(--toast-height))] [--offset-y:calc(var(--toast-offset-y)*-1+calc(var(--toast-index)*var(--gap)*-1)+var(--toast-swipe-movement-y))] [--peek:0.75rem] [--scale:calc(max(0,1-(var(--toast-index)*0.1)))] [--shrink:calc(1-var(--scale))]',
  '[transform:translateX(var(--toast-swipe-movement-x))_translateY(calc(var(--toast-swipe-movement-y)-(var(--toast-index)*var(--peek))-(var(--shrink)*var(--toast-height))))_scale(var(--scale))]',
  "after:absolute after:top-full after:left-0 after:h-[calc(var(--gap)+1px)] after:w-full after:content-['']",
  'data-expanded:h-(--toast-height) data-expanded:[transform:translateX(var(--toast-swipe-movement-x))_translateY(var(--offset-y))]',
  'data-limited:opacity-0 data-starting-style:translate-y-[150%]',
  '[&[data-ending-style]:not([data-limited]):not([data-swipe-direction])]:translate-y-[150%]',
  'data-swiping:motion-safe:duration-0 motion-safe:transition-[opacity,transform] motion-safe:duration-(--duration-slow) motion-safe:ease-(--ease-emphasized)',
);

const ICON_CLASSES: Record<ToastVariant, string> = {
  success: 'text-success-foreground',
  error: 'text-destructive-foreground',
  info: 'text-info-foreground',
};

function variantOf(type: string | undefined): ToastVariant {
  return type === 'success' || type === 'error' ? type : 'info';
}

function ToastIcon({ type }: { type: string | undefined }) {
  const variant = variantOf(type);
  const Icon =
    variant === 'success'
      ? CircleCheck
      : variant === 'error'
        ? CircleAlert
        : Info;
  return (
    <span
      data-slot="toast-icon"
      data-variant={variant}
      className={cn(
        'flex shrink-0 items-start overflow-hidden pt-px [&_svg]:pointer-events-none [&_svg]:size-[18px]',
        ICON_CLASSES[variant],
      )}
    >
      <Icon aria-hidden="true" />
    </span>
  );
}

function ToastList() {
  const { toasts } = ToastPrimitive.useToastManager();
  return toasts.map((toast) => (
    <ToastPrimitive.Root
      key={toast.id}
      toast={toast}
      data-slot="toast"
      data-variant={variantOf(toast.type)}
      className={ROOT_CLASSES}
    >
      <ToastPrimitive.Content
        data-slot="toast-content"
        className="flex h-full items-center gap-3 overflow-hidden p-3 opacity-100 has-data-[slot=toast-description]:items-start data-behind:opacity-0 data-expanded:opacity-100 motion-safe:transition-opacity motion-safe:duration-(--duration-fast) motion-safe:ease-(--ease-standard)"
      >
        <ToastIcon type={toast.type} />
        <div className="flex min-w-0 flex-1 flex-col gap-1 overflow-hidden break-words">
          <ToastPrimitive.Title
            data-slot="toast-title"
            className="font-medium text-sm leading-5"
          />
          <ToastPrimitive.Description
            data-slot="toast-description"
            className="text-muted-foreground text-sm leading-5"
          />
        </div>
        <ToastPrimitive.Close
          data-slot="toast-close"
          aria-label="Dismiss"
          render={<Button variant="ghost" size="icon-sm" />}
          className="relative shrink-0 text-foreground after:absolute after:-inset-2 after:content-[''] focus-visible:ring-offset-popover"
        >
          <X aria-hidden="true" className="size-4" />
        </ToastPrimitive.Close>
      </ToastPrimitive.Content>
    </ToastPrimitive.Root>
  ));
}

/** Holds the page's toasts; mount once, around the app. */
export function Toaster({ children }: { children: ReactNode }) {
  return (
    <ToastPrimitive.Provider limit={5}>
      {children}
      <ToastPrimitive.Portal data-slot="toast-portal">
        <ToastPrimitive.Viewport
          data-slot="toast-viewport"
          className="pointer-events-none fixed inset-x-4 bottom-4 z-50 mx-auto w-auto max-w-[400px] outline-none sm:right-4 sm:left-auto sm:mx-0 sm:w-full"
        >
          <ToastList />
        </ToastPrimitive.Viewport>
      </ToastPrimitive.Portal>
    </ToastPrimitive.Provider>
  );
}
