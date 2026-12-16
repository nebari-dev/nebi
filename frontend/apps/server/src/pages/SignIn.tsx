import { Alert, AlertDescription } from '@nebi/ui/components/ui/alert';
import { Button } from '@nebi/ui/components/ui/button';
import { Input } from '@nebi/ui/components/ui/input';
import { type FormEvent, useId, useState } from 'react';
import { Navigate, useSearchParams } from 'react-router-dom';
import { useAuth } from '@/auth/context';
import { parseGroups, usernameProblem } from '@/auth/dummy';
import { AppHeader } from '@/components/layout/AppHeader';
import { HOME, safeReturnTo } from '@/lib/returnTo';

const reasons: Record<string, string> = {
  expired: 'Your session ended. Sign in again to go on.',
  failed: 'Sign-in did not finish. Try again.',
  unavailable:
    'The sign-in provider could not be reached. Check your network, then try again.',
};

/**
 * The sign-in screen: the one page open without a caller, with the
 * callback. It is not in the prototype; it is built in the prototype's
 * dialog and form language ("Sign in to <host>").
 */
export default function SignIn() {
  const { config, session } = useAuth();
  const [params] = useSearchParams();
  const returnTo = safeReturnTo(params.get('returnTo')) ?? HOME;
  const reason = reasons[params.get('reason') ?? ''];

  if (session) return <Navigate to={returnTo} replace />;

  return (
    <div className="flex min-h-screen flex-col bg-canvas">
      <AppHeader showNav={false} />
      <main className="flex flex-1 items-start justify-center px-4 py-16">
        <section
          aria-labelledby="sign-in-title"
          className="grid w-full max-w-lg gap-4 rounded-md border border-border bg-popover p-6 text-popover-foreground shadow-lg"
        >
          <h1
            id="sign-in-title"
            className="font-semibold text-foreground text-lg"
          >
            Sign in to {window.location.host}
          </h1>
          {reason ? (
            <Alert variant="warning">
              <AlertDescription>{reason}</AlertDescription>
            </Alert>
          ) : null}
          {config.type === 'dummy' ? (
            <DummySignIn />
          ) : (
            <ProviderSignIn returnTo={returnTo} />
          )}
        </section>
      </main>
    </div>
  );
}

function ProviderSignIn({ returnTo }: { returnTo: string }) {
  const { startSignIn } = useAuth();
  const [busy, setBusy] = useState(false);
  return (
    <>
      <p className="text-foreground text-sm">
        Sign in with your organization’s sign-in provider.
      </p>
      <div className="flex justify-end">
        <Button
          loading={busy}
          onClick={() => {
            setBusy(true);
            void startSignIn(returnTo).finally(() => setBusy(false));
          }}
        >
          Sign in
        </Button>
      </div>
    </>
  );
}

function DummySignIn() {
  const { signInWithDummy } = useAuth();
  const usernameId = useId();
  const groupsId = useId();
  const usernameHelpId = useId();
  const groupsHelpId = useId();
  const [username, setUsername] = useState('');
  const [groups, setGroups] = useState('');
  const [problem, setProblem] = useState<string | null>(null);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const found = usernameProblem(username);
    setProblem(found);
    if (found) return;
    // SignIn then has a session and goes on to the page to return to.
    signInWithDummy(username.trim(), parseGroups(groups));
  };

  return (
    <form className="grid gap-4" onSubmit={submit} noValidate>
      <p className="text-foreground text-sm">
        Enter the user to sign in as, and the groups they are in.
      </p>
      <div className="grid gap-1.5">
        <label
          htmlFor={usernameId}
          className="font-medium text-foreground text-sm"
        >
          Username
        </label>
        <Input
          id={usernameId}
          name="username"
          autoComplete="username"
          autoFocus
          value={username}
          aria-invalid={problem ? true : undefined}
          aria-describedby={usernameHelpId}
          onChange={(event) => {
            setUsername(event.target.value);
            setProblem(null);
          }}
        />
        <p
          id={usernameHelpId}
          className={
            problem
              ? 'text-destructive-foreground text-sm'
              : 'text-muted-foreground text-sm'
          }
        >
          {problem ?? 'The name you will be known by on this server.'}
        </p>
      </div>
      <div className="grid gap-1.5">
        <label
          htmlFor={groupsId}
          className="font-medium text-foreground text-sm"
        >
          Groups
        </label>
        <Input
          id={groupsId}
          name="groups"
          autoComplete="off"
          value={groups}
          aria-describedby={groupsHelpId}
          onChange={(event) => setGroups(event.target.value)}
        />
        <p id={groupsHelpId} className="text-muted-foreground text-sm">
          Group names, separated by commas. Optional.
        </p>
      </div>
      <div className="flex justify-end pt-2">
        <Button render={<button type="submit" />}>Sign in</Button>
      </div>
    </form>
  );
}
