// "Add a registry": a name, the address (a host with an optional scheme
// and namespace), and the username and password or token to sign in with.
// The password is sent once (POST /registries) and kept nowhere in the
// page: it is not a variable of the mutation, so the query client never
// holds it, the process stores it, and no answer returns it. Not in the
// prototype ("Add a registry isn’t in the prototype yet"): built in the
// visual language of its dialogs. Used on the Registries page and from the
// projects list's empty state (AddRegistryButton).

import { Banner } from '@nebi/ui/components/banner';
import { FormField } from '@nebi/ui/components/form-field';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@nebi/ui/components/ui/dialog';
import { Input } from '@nebi/ui/components/ui/input';
import { toast } from '@nebi/ui/components/ui/toast';
import { Plus, TriangleAlert } from 'lucide-react';
import { type FormEvent, type ReactElement, useRef, useState } from 'react';
import { ApiError } from '@/api/errors';
import {
  useAddRegistry,
  useCheckRegistry,
  useRegistries,
  useRemoveRegistry,
} from '@/hooks/useRegistries';
import { errorText } from '@/lib/errors';
import { registryFieldError } from './registryErrors';
import { SECRET_HINT } from './secretStore';

// The refusals of POST /registries that belong to a field.
const SECRET_CODES = new Set(['secret_store_not_configured']);

function errorFor(error: unknown, field: string): string | undefined {
  if (field === 'secret') {
    return error instanceof ApiError && SECRET_CODES.has(error.code)
      ? errorText(error)
      : undefined;
  }
  return registryFieldError(error, field);
}

function onAnyField(error: unknown): boolean {
  return ['name', 'url', 'secret'].some((f) => errorFor(error, f));
}

/** The dialog's content, inside a <Dialog> whose trigger opens it. */
function AddRegistryDialogContent({ onDone }: { onDone: () => void }) {
  return (
    <DialogContent>
      <DialogHeader>
        <DialogTitle>Add a registry</DialogTitle>
        <DialogDescription>
          Publish versions to it, and import projects from it.
        </DialogDescription>
      </DialogHeader>
      <AddRegistryForm onDone={onDone} />
    </DialogContent>
  );
}

// Mounted while the dialog is open, so each opening starts empty.
function AddRegistryForm({ onDone }: { onDone: () => void }) {
  const registries = useRegistries();
  const store = registries.data?.secret_store;
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [username, setUsername] = useState('');
  const [secret, setSecret] = useState('');
  const secretRef = useRef('');
  secretRef.current = secret;
  const add = useAddRegistry(() => secretRef.current || undefined);
  const check = useCheckRegistry();
  const remove = useRemoveRegistry();
  const [checkError, setCheckError] = useState<unknown>(undefined);
  const activeError = add.error ?? checkError;
  const [missing, setMissing] = useState<{ name?: boolean; url?: boolean }>({});

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const gaps = { name: !name.trim(), url: !url.trim() };
    setMissing(gaps);
    if (gaps.name || gaps.url) return;
    add.mutate(
      {
        name: name.trim(),
        url: url.trim(),
        username: username.trim() || undefined,
      },
      {
        onSuccess: (registry) => {
          setCheckError(undefined);
          check.mutate(registry.id ?? '', {
            onSuccess: () => {
              setSecret('');
              toast.add({
                type: 'success',
                title: 'Registry added',
                description: `${registry.name} (${registry.host})`,
              });
              onDone();
            },
            onError: (err) => {
              setCheckError(err);
              if (registry.id) remove.mutate(registry.id);
            },
          });
        },
      },
    );
  };
  const edit =
    (set: (value: string) => void, field?: 'name' | 'url') =>
    (event: { target: { value: string } }) => {
      set(event.target.value);
      if (field) setMissing((m) => ({ ...m, [field]: false }));
      if (add.error) add.reset();
      if (checkError) setCheckError(undefined);
    };

  return (
    <form className="flex flex-col gap-4" onSubmit={submit} noValidate>
      <FormField
        label="Name"
        error={missing.name ? 'Enter a name.' : errorFor(activeError, 'name')}
      >
        {(control) => (
          <Input
            {...control}
            value={name}
            onChange={edit(setName, 'name')}
            placeholder="GitHub Container Registry"
            autoComplete="off"
          />
        )}
      </FormField>
      <FormField
        label="Address"
        description="A host and an optional namespace, such as ghcr.io/nebari-dev. Start with http:// for a registry without TLS."
        error={
          missing.url
            ? 'Enter the registry’s address.'
            : errorFor(activeError, 'url')
        }
      >
        {(control) => (
          <Input
            {...control}
            value={url}
            onChange={edit(setUrl, 'url')}
            placeholder="ghcr.io/nebari-dev"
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
        label="Password or token"
        description={store ? SECRET_HINT[store] : undefined}
        error={errorFor(activeError, 'secret')}
      >
        {(control) => (
          <Input
            {...control}
            type="password"
            value={secret}
            onChange={edit(setSecret)}
            disabled={store === 'none'}
            autoComplete="new-password"
          />
        )}
      </FormField>
      {activeError && !onAnyField(activeError) ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title="The registry wasn’t added"
          description={errorText(activeError)}
        />
      ) : null}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          render={<button type="submit" />}
          loading={add.isPending || check.isPending}
        >
          Add registry
        </Button>
      </DialogFooter>
    </form>
  );
}

interface AddRegistryButtonProps {
  /** The button's look; the Registries page's is primary, an empty state's secondary. */
  variant?: 'default' | 'secondary';
  /** The button's words; "Add a registry" by default. */
  children?: ReactElement | string;
}

/**
 * "Add a registry" and its dialog: the entry point of the projects list's
 * empty state (part 2's slot) and of the Registries page.
 */
export function AddRegistryButton({
  variant = 'secondary',
  children = 'Add a registry',
}: AddRegistryButtonProps) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger render={<Button variant={variant} />}>
        {variant === 'default' ? <Plus aria-hidden="true" /> : null}
        {children}
      </DialogTrigger>
      <AddRegistryDialogContent onDone={() => setOpen(false)} />
    </Dialog>
  );
}
