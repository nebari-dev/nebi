import { act, renderHook } from '@testing-library/react';
import { expect, it } from 'vitest';
import { useDialogTarget } from './useDialogTarget';

it('keeps the target while the dialog closes, and drops it once closed', () => {
  const { result } = renderHook(() => useDialogTarget<string>());
  expect(result.current).toMatchObject({ target: undefined, open: false });
  act(() => result.current.show('a'));
  expect(result.current).toMatchObject({ target: 'a', open: true });
  act(() => result.current.onOpenChange(false));
  expect(result.current).toMatchObject({ target: 'a', open: false });
  act(() => result.current.clear());
  expect(result.current.target).toBeUndefined();
});

it('keeps a target shown again before the last dialog was gone', () => {
  const { result } = renderHook(() => useDialogTarget<string>());
  act(() => result.current.show('a'));
  act(() => result.current.onOpenChange(false));
  act(() => result.current.show('b'));
  act(() => result.current.clear());
  expect(result.current).toMatchObject({ target: 'b', open: true });
});
