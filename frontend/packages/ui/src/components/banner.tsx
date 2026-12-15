import {
  Alert,
  AlertAction,
  AlertDescription,
  AlertTitle,
} from '@nebi/ui/components/ui/alert';
import { cn } from '@nebi/ui/lib/utils';
import type { ReactNode } from 'react';

/**
 * The banner's look. warning: "New versions on the server", "Tags differ
 * from the server", "Sign-in expired". destructive: a failed install, a
 * failed job. info: the install progress strip. success and default for
 * the rest.
 */
export type BannerVariant =
  | 'default'
  | 'info'
  | 'success'
  | 'warning'
  | 'destructive';

interface BannerProps {
  variant?: BannerVariant;
  title: ReactNode;
  description?: ReactNode;
  /** The action in the top-right corner, such as "Choose" or "Try again". */
  action?: ReactNode;
  /** A leading lucide icon. */
  icon?: ReactNode;
  className?: string;
}

/**
 * A banner as the prototype has them (data-slot alert): a 1px border and
 * text in the variant's foreground colour on its pale fill, a title line
 * and a description, and the action top-right. Warning and destructive
 * banners are role alert, the others role status.
 */
export function Banner({
  variant = 'default',
  title,
  description,
  action,
  icon,
  className,
}: BannerProps) {
  const info = variant === 'info';
  return (
    <Alert
      variant={info ? 'default' : variant}
      role={info ? 'status' : undefined}
      data-variant={variant}
      className={cn(
        info &&
          'border-info-foreground bg-info text-info-foreground *:data-[slot=alert-description]:text-info-foreground',
        className,
      )}
    >
      {icon}
      <AlertTitle>{title}</AlertTitle>
      {description ? <AlertDescription>{description}</AlertDescription> : null}
      {action ? <AlertAction>{action}</AlertAction> : null}
    </Alert>
  );
}
