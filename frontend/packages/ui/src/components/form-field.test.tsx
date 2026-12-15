import { FormField } from '@nebi/ui/components/form-field';
import { Input } from '@nebi/ui/components/ui/input';
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

describe('FormField', () => {
  it('wires an Input to its label and its description', () => {
    render(
      <FormField label="Project name" description="Letters and digits.">
        <Input />
      </FormField>,
    );
    const input = screen.getByRole('textbox', { name: 'Project name' });
    expect(input).toHaveAccessibleDescription('Letters and digits.');
    expect(input).not.toHaveAttribute('aria-invalid');
  });

  it('shows the error in place of the description', () => {
    render(
      <FormField
        label="Project name"
        description="Letters and digits."
        error="Enter a project name."
      >
        <Input />
      </FormField>,
    );
    const input = screen.getByRole('textbox', { name: 'Project name' });
    expect(input).toHaveAccessibleDescription('Enter a project name.');
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(screen.queryByText('Letters and digits.')).not.toBeInTheDocument();
  });

  it('gives any other control its wiring through the render function', () => {
    render(
      <FormField label="Registry" error="Choose a registry.">
        {(control) => <button type="button" {...control} />}
      </FormField>,
    );
    const control = screen.getByRole('button', { name: 'Registry' });
    expect(control).toHaveAttribute('aria-invalid', 'true');
    expect(control).toHaveAccessibleDescription('Choose a registry.');
  });
});
