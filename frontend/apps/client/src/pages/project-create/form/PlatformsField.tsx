import type { Ref } from 'react';
import { isPlatformName, PLATFORM_NAMES, platformLabel } from '../manifest';
import { ChipsField } from './ChipsField';

interface PlatformsFieldProps {
  /** This machine's platform, offered first and named so. */
  machine: string;
  value: string[];
  onChange: (platforms: string[]) => void;
  error?: string | null;
  description?: string;
  inputRef?: Ref<HTMLInputElement>;
}

/**
 * The platforms pixi solves for, on the create and new-version forms: the
 * chips field, offering this machine's platform ("osx-arm64 · this
 * machine") and the common ones, and taking any other pixi platform name
 * typed in.
 */
export function PlatformsField({
  machine,
  value,
  onChange,
  error,
  description = 'Your machine’s platform is added. For uncommon platforms, type pixi’s name (e.g. linux-ppc64le).',
  inputRef,
}: PlatformsFieldProps) {
  return (
    <ChipsField
      label="Platforms"
      values={value}
      onChange={onChange}
      options={[
        machine,
        ...Object.keys(PLATFORM_NAMES).filter((p) => p !== machine),
      ]}
      labelOf={(p) => platformLabel(p, machine)}
      custom={(typed) => {
        const name = typed.toLowerCase();
        return name && isPlatformName(name) ? name : null;
      }}
      placeholder="Add a platform"
      emptyText="No match. Type pixi’s name for it, e.g. linux-ppc64le."
      description={description}
      error={error}
      inputRef={inputRef}
    />
  );
}
