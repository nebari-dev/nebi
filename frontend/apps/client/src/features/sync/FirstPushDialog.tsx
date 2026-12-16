// "Create this project on the server?" (screens/c42 to c45): the first
// push of a project that has no link always asks for its name on the
// server, filled in with the local name, and says that the push creates
// the project and that the user will be its owner (answer 6 of
// https://github.com/nebari-dev/nebi/issues/739). A name the server
// already has shows at the field: a name in the server project list this
// machine knows is refused before anything is sent, and a name the push
// job is refused for (server_name_taken) opens the dialog again with it.
import { Banner } from '@nebi/ui/components/banner';
import { FormField } from '@nebi/ui/components/form-field';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { Input } from '@nebi/ui/components/ui/input';
import { TriangleAlert } from 'lucide-react';
import { type FormEvent, useState } from 'react';
import { isApiError } from '@/api/errors';
import { errorText } from '@/lib/errors';

const TAKEN = 'This name is already taken on the server.';
const EMPTY = 'Enter a name.';

interface FirstPushDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The name to fill in. */
  name: string;
  /** Names the server refused as taken. */
  taken: string[];
  /** The names of the server projects this machine knows of. */
  known: string[];
  /** Starts the push; rejects with the API's refusal. */
  onPush: (name: string) => Promise<unknown>;
}

export function FirstPushDialog(props: FirstPushDialogProps) {
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className="max-w-[520px]">
        {props.open ? <Form {...props} /> : null}
      </DialogContent>
    </Dialog>
  );
}

function Form({
  onOpenChange,
  name: initial,
  taken,
  known,
  onPush,
}: FirstPushDialogProps) {
  const [name, setName] = useState(initial);
  const [refused, setRefused] = useState(() =>
    taken.map((n) => n.toLowerCase()),
  );
  const [error, setError] = useState<unknown>(null);
  const [pending, setPending] = useState(false);
  const trimmed = name.trim();
  const lower = trimmed.toLowerCase();
  const isTaken = refused.includes(lower);
  const invalid =
    isApiError(error) && error.code === 'invalid_name'
      ? errorText(error)
      : null;
  const fieldError = !trimmed ? EMPTY : isTaken ? TAKEN : invalid;
  const dialogError = error && !invalid ? errorText(error) : null;

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!trimmed || isTaken || pending) return;
    if (known.some((n) => n.toLowerCase() === lower)) {
      setRefused((list) => [...list, lower]);
      return;
    }
    setError(null);
    setPending(true);
    try {
      await onPush(trimmed);
      onOpenChange(false);
    } catch (refusal) {
      if (isApiError(refusal) && refusal.code === 'server_name_taken') {
        setRefused((list) => [...list, lower]);
      } else {
        setError(refusal);
      }
    } finally {
      setPending(false);
    }
  };

  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <DialogHeader>
        <DialogTitle>Create this project on the server?</DialogTitle>
      </DialogHeader>
      <FormField
        label="Name on the server"
        description="The name on this machine doesn’t change."
        error={fieldError}
      >
        {(control) => (
          <Input
            {...control}
            value={name}
            onChange={(event) => {
              setName(event.target.value);
              setError(null);
            }}
            onFocus={(event) => event.currentTarget.select()}
            autoFocus
            spellCheck={false}
            autoComplete="off"
          />
        )}
      </FormField>
      <p className="text-foreground text-sm">
        This creates the project on the server with all its versions. You’ll be
        the owner. Only you and server admins can see it until you share it.
      </p>
      {dialogError ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title="Couldn’t push"
          description={dialogError}
        />
      ) : null}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          render={<button type="submit" />}
          disabled={!!fieldError && !pending}
          loading={pending}
          loadingText="Create and push"
        >
          Create and push
        </Button>
      </DialogFooter>
    </form>
  );
}
