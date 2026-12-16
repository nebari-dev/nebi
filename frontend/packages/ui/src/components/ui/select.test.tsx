import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@nebi/ui/components/ui/select';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

describe('SelectTrigger', () => {
  it('holds the value and a hidden chevron, and no stray glyph in its text', () => {
    render(
      <Select
        defaultValue="linux-64"
        items={[{ value: 'linux-64', label: 'linux-64' }]}
      >
        <SelectTrigger aria-label="Platform">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="linux-64">linux-64</SelectItem>
        </SelectContent>
      </Select>,
    );
    const trigger = screen.getByRole('combobox', { name: 'Platform' });
    // Base UI's Select.Icon brings a "▼" of its own; the chevron replaces it.
    expect(trigger.textContent).toBe('linux-64');
    const chevron = trigger.querySelector('svg.lucide-chevron-down');
    expect(chevron).toHaveAttribute('aria-hidden', 'true');
    expect(chevron).toHaveClass(
      'pointer-events-none',
      'size-4',
      'text-muted-foreground',
    );
    expect(chevron?.textContent).toBe('');
  });
});
