// "Edit <name>": PATCH /registries/{id} with the fields that changed. The
// address cannot change. The saved password is never shown: a new one
// replaces it, and "Remove the saved password" deletes it. A new password
// is not a variable of the mutation, so the query client never holds it. A registry
// found not to delete published content can be asked again on the next
// unpublish (reset_unpublish).

import { Banner } from '@nebi/ui/components/banner';
import { FormField } from '@nebi/ui/components/form-field';
import { Button } from '@nebi/ui/components/ui/button';
import {
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { Input } from '@nebi/ui/components/ui/input';
import { Switch } from '@nebi/ui/components/ui/switch';
import { toast } from '@nebi/ui/components/ui/toast';
import { TriangleAlert } from 'lucide-react';
import { type FormEvent, type RefObject, useId, useRef, useState } from 'react';
import { ApiError } from '@/api/errors';
import type { Registry, UpdateRegistryRequest } from '@/api/registries';
import { registryFieldError } from '@/features/registry-import/registryErrors';
import { SECRET_HINT } from '@/features/registry-import/secretStore';
import { useRegistries, useUpdateRegistry } from '@/hooks/useRegistries';
import { errorText } from '@/lib/errors';
import { addressOf } from './address';

// Where the refusals of PATCH /registries/{id} show.
function errorFor(error: unknown, field: string): string | undefined {
  if (!(error instanceof ApiError)) return undefined;
  if (field === 'namespace') {
    return error.code === 'invalid_registry' ? errorText(error) : undefined;
  }
  if (field === 'secret') {
    return error.code === 'secret_store_not_configured'
      ? errorText(error)
      : undefined;
  }
  return registryFieldError(error, field);
}

const FIELDS = ['name', 'namespace', 'secret'];

export function EditRegistryDialogContent({
  registry,
  finalFocus,
  onDone,
}: {
  registry: Registry;
  finalFocus?: RefObject<HTMLElement | null>;
  onDone: () => void;
}) {
  return (
    <DialogContent finalFocus={finalFocus}>
      <DialogHeader>
        <DialogTitle>{`Edit ${registry.name}`}</DialogTitle>
      </DialogHeader>
      <EditRegistryForm registry={registry} onDone={onDone} />
    </DialogContent>
  );
}

// Mounted while the dialog is open, so each opening starts from the saved values.
function EditRegistryForm({
  registry,
  onDone,
}: {
  registry: Registry;
  onDone: () => void;
}) {
  const store = useRegistries().data?.secret_store;
  const [name, setName] = useState(registry.name ?? '');
  const [namespace, setNamespace] = useState(registry.namespace ?? '');
  const [username, setUsername] = useState(registry.username ?? '');
  const [secret, setSecret] = useState('');
  const [clearSecret, setClearSecret] = useState(false);
  // What PATCH sends as secret, read when the call runs.
  const newSecret = clearSecret ? '' : secret || undefined;
  const secretRef = useRef(newSecret);
  secretRef.current = newSecret;
  const update = useUpdateRegistry(registry.id ?? '', () => secretRef.current);
  const [resetUnpublish, setResetUnpublish] = useState(false);
  const [missingName, setMissingName] = useState(false);
  const resetId = useId();

  const body: Omit<UpdateRegistryRequest, 'secret'> = {};
  if (name.trim() !== registry.name) body.name = name.trim();
  if (namespace.trim() !== (registry.namespace ?? '')) {
    body.namespace = namespace.trim();
  }
  if (username.trim() !== (registry.username ?? '')) {
    body.username = username.trim();
  }
  if (resetUnpublish) body.reset_unpublish = true;
  const changed = Object.keys(body).length > 0 || newSecret !== undefined;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!name.trim()) {
      setMissingName(true);
      return;
    }
    update.mutate(body, {
      onSuccess: (saved) => {
        setSecret('');
        toast.add({ type: 'success', title: `${saved.name} saved` });
        onDone();
      },
    });
  };
  const edit =
    (set: (value: string) => void) =>
    (event: { target: { value: string } }) => {
      set(event.target.value);
      setMissingName(false);
      if (update.error) update.reset();
    };
  const general =
    update.error && !FIELDS.some((f) => errorFor(update.error, f))
      ? update.error
      : undefined;

  return (
    <form className="flex flex-col gap-4" onSubmit={submit} noValidate>
      <FormField
        label="Name"
        error={missingName ? 'Enter a name.' : errorFor(update.error, 'name')}
      >
        {(control) => (
          <Input
            {...control}
            value={name}
            onChange={edit(setName)}
            autoComplete="off"
          />
        )}
      </FormField>
      <FormField
        label="Address"
        description="The address can’t be changed. To use another, remove this registry and add it again."
      >
        {(control) => (
          <Input
            {...control}
            value={addressOf({ ...registry, namespace: '' })}
            readOnly
            className="bg-muted text-muted-foreground-strong"
          />
        )}
      </FormField>
      <FormField
        label="Namespace"
        description="Where versions are published by default, such as nebari-dev. Optional."
        error={errorFor(update.error, 'namespace')}
      >
        {(control) => (
          <Input
            {...control}
            value={namespace}
            onChange={edit(setNamespace)}
            autoComplete="off"
            spellCheck={false}
          />
        )}
      </FormField>
      <FormField
        label="Username"
        description="Optional. Leave empty to read anonymously."
      >
        {(control) => (
          <Input
            {...control}
            value={username}
            onChange={edit(setUsername)}
            autoComplete="off"
            spellCheck={false}
          />
        )}
      </FormField>
      <FormField
        label={
          registry.has_secret ? 'New password or token' : 'Password or token'
        }
        description={
          clearSecret
            ? 'The saved password is removed when you save.'
            : registry.has_secret
              ? 'A password is saved. Leave this empty to keep it.'
              : store
                ? SECRET_HINT[store]
                : undefined
        }
        error={errorFor(update.error, 'secret')}
      >
        {(control) => (
          <div className="flex flex-col items-start gap-1">
            <Input
              {...control}
              type="password"
              value={secret}
              onChange={edit(setSecret)}
              disabled={clearSecret || store === 'none'}
              autoComplete="new-password"
            />
            {registry.has_secret ? (
              <Button
                type="button"
                variant="link"
                size="xs"
                className="h-auto px-0"
                onClick={() => {
                  setClearSecret((v) => !v);
                  setSecret('');
                }}
              >
                {clearSecret
                  ? 'Keep the saved password'
                  : 'Remove the saved password'}
              </Button>
            ) : null}
          </div>
        )}
      </FormField>
      {registry.unpublish === 'unsupported' ? (
        <div className="flex items-start justify-between gap-4">
          <div className="flex flex-col gap-1">
            <span id={resetId} className="font-medium text-foreground text-sm">
              Try unpublishing again
            </span>
            <span className="text-muted-foreground text-xs">
              This registry didn’t delete published content, so unpublishing
              there only forgets it here. Turn this on if its settings changed.
            </span>
          </div>
          <Switch
            aria-labelledby={resetId}
            checked={resetUnpublish}
            onCheckedChange={(on) => setResetUnpublish(on)}
          />
        </div>
      ) : null}
      {general ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title="The changes weren’t saved"
          description={errorText(general)}
        />
      ) : null}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          render={<button type="submit" />}
          disabled={!changed}
          loading={update.isPending}
        >
          Save
        </Button>
      </DialogFooter>
    </form>
  );
}
