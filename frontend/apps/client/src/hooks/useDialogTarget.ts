import { useState } from 'react';

/**
 * What a dialog is about, for a dialog that a row opens. The target stays
 * while the dialog closes, so its exit animation plays, and goes once it is
 * closed: render the dialog while there is a target, with
 * onClosed={dialog.clear}.
 */
export function useDialogTarget<T>() {
  const [state, setState] = useState<{ target: T; open: boolean } | null>(null);
  return {
    target: state?.target,
    open: state?.open ?? false,
    show: (target: T) => setState({ target, open: true }),
    /** For onOpenChange: closes the dialog, and keeps its target. */
    onOpenChange: (open: boolean) => setState((s) => s && { ...s, open }),
    clear: () => setState((s) => (s?.open ? s : null)),
  };
}
