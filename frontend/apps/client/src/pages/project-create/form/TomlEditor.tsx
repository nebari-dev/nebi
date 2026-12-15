import { Button } from '@nebi/ui/components/ui/button';
import { cn } from '@nebi/ui/lib/utils';
import { Check, Copy } from 'lucide-react';
import { type Ref, useEffect, useState } from 'react';

interface TomlEditorProps {
  value: string;
  onChange: (value: string) => void;
  invalid?: boolean;
  /** The id of the error under the editor. */
  describedBy?: string;
  minRows?: number;
  textareaRef?: Ref<HTMLTextAreaElement>;
}

/** The pixi.toml editor: a header with Copy, line numbers and the text. */
export function TomlEditor({
  value,
  onChange,
  invalid,
  describedBy,
  minRows = 12,
  textareaRef,
}: TomlEditorProps) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(timer);
  }, [copied]);
  const lines = value.split('\n').length;
  return (
    <div
      className={cn(
        'overflow-hidden rounded-md border border-border bg-muted focus-within:ring-2 focus-within:ring-ring',
        invalid &&
          'border-destructive-foreground ring-2 ring-destructive-foreground focus-within:ring-destructive-foreground',
      )}
    >
      <div className="flex items-center justify-between py-0.5 pr-0.5 pl-1.5">
        <span className="font-mono text-muted-foreground-strong text-xs! leading-4">
          pixi.toml
        </span>
        <Button
          variant="ghost"
          size="icon-xs"
          aria-label={copied ? 'Copied' : 'Copy pixi.toml'}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(value);
              setCopied(true);
            } catch {
              setCopied(false);
            }
          }}
        >
          {copied ? <Check /> : <Copy />}
        </Button>
      </div>
      <div className="flex gap-2.5 border-border border-t bg-card p-1.5 font-mono text-xs! leading-4">
        <div
          aria-hidden
          className="select-none text-right text-muted-foreground tabular-nums"
        >
          {Array.from({ length: lines }, (_, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: line numbers are their index.
            <div key={i}>{i + 1}</div>
          ))}
        </div>
        <textarea
          ref={textareaRef}
          aria-label="pixi.toml"
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy}
          value={value}
          onChange={(event) => onChange(event.target.value)}
          rows={Math.max(lines, minRows)}
          spellCheck={false}
          autoCapitalize="off"
          autoCorrect="off"
          wrap="off"
          className="min-w-0 flex-1 resize-none overflow-x-auto overflow-y-hidden whitespace-pre bg-transparent text-foreground outline-none"
        />
      </div>
    </div>
  );
}
