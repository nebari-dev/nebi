import { Button } from '@nebi/ui/components/ui/button';
import { CodeXml, LayoutTemplate } from 'lucide-react';

export type EditorMode = 'gui' | 'toml';

/** The switch between the form and the pixi.toml editor, top right. */
export function EditorModeSwitch({
  mode,
  onSwitch,
}: {
  mode: EditorMode;
  onSwitch: () => void;
}) {
  return (
    <div className="flex w-[300px] max-w-full shrink-0 flex-col items-end gap-0.5">
      <Button type="button" variant="outline" onClick={onSwitch}>
        {mode === 'gui' ? <CodeXml /> : <LayoutTemplate />}
        {mode === 'gui' ? 'Open in TOML editor' : 'Open in GUI editor'}
      </Button>
      {mode === 'toml' && (
        <p className="text-right text-muted-foreground text-sm">
          You may lose some data that isn’t supported in the GUI editor.
        </p>
      )}
    </div>
  );
}
