import { Toast as ToastPrimitive } from '@base-ui/react/toast';
import type { ReactNode } from 'react';

export type ToastVariant = 'success' | 'error' | 'info';

/** Shows a toast: `toast({ title, description, type })`. */
export function useToast() {
  const manager = ToastPrimitive.useToastManager();
  return (options: {
    title: ReactNode;
    description?: ReactNode;
    type?: ToastVariant;
  }) =>
    manager.add({
      ...options,
      type: options.type ?? 'info',
      priority: options.type === 'error' ? 'high' : 'low',
    });
}
