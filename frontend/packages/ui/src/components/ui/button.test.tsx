import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Button } from './button';

// The class that sizes an icon the caller did not size itself. jsdom draws
// nothing, so the test reads the one such class the button ends up with
// (cn() keeps the last of conflicting classes, as the browser would apply).
const ICON_SIZE = /^\[&_svg:not\(\[class\*='size-'\]\)\]:(size-.+)$/;

function iconSizeClasses(size: Parameters<typeof Button>[0]['size']) {
  render(
    <Button size={size} aria-label="Act">
      <svg aria-hidden="true" />
    </Button>,
  );
  return screen
    .getByRole('button', { name: 'Act' })
    .className.split(' ')
    .flatMap((c) => ICON_SIZE.exec(c)?.[1] ?? []);
}

describe('Button icon sizes', () => {
  // Measured on the prototype (https://nebi-client-prototype.vercel.app/):
  // 12 px in xs (Edit tags), 16 px in sm (the project header and the
  // version toolbar), default, icon and icon-sm, 14 px in icon-xs (Copy
  // ID), 18 px in lg (Add package).
  it.each([
    ['xs', 'size-3'],
    ['sm', 'size-4'],
    ['default', 'size-4'],
    ['lg', 'size-[18px]'],
    ['icon-xs', 'size-3.5'],
    ['icon-sm', 'size-4'],
    ['icon', 'size-4'],
    ['icon-lg', 'size-[18px]'],
  ] as const)('draws an icon in a %s button at %s', (size, expected) => {
    expect(iconSizeClasses(size)).toEqual([expected]);
  });

  it('leaves an icon that sets its own size alone', () => {
    render(
      <Button size="xs" aria-label="Act">
        <svg aria-hidden="true" className="size-4" />
      </Button>,
    );
    const button = screen.getByRole('button', { name: 'Act' });
    // The variant's selector skips an svg whose class names a size.
    expect(button.querySelector("svg:not([class*='size-'])")).toBeNull();
  });
});
