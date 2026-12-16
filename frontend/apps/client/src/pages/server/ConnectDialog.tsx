// Connect server and sign in, as the prototype has them. The steps:
//
//   url       "Connect server": the Server URL. Connect probes the server
//             (POST /server/probe) and, for a server with sign-in (oidc),
//             starts a device sign-in (POST /server/sign-ins).
//   starting  "Sign in again" opens here: the same probe and start, for the
//             URL the connection already has.
//   signin    "Sign in to <host>": the Browser tab shows the code until the
//             sign-in is approved (GET /server/sign-ins/{id}, polled), and
//             the API token tab connects with a pasted token
//             (POST /server/connect). A dummy server, which has no identity
//             provider, gets the token field alone (assumption 49 of
//             https://github.com/nebari-dev/nebi/issues/740).
//   refused, expired, failed
//             The sign-in ended without a connection; "Get a new code"
//             starts another.
//
// Closing the dialog cancels a pending sign-in, and one still starting is
// cancelled as soon as it has an ID. The pasted token lives in this
// component's state until it is sent, and nowhere else.

import { FormField } from '@nebi/ui/components/form-field';
import { LoadingState } from '@nebi/ui/components/state-blocks';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { Input } from '@nebi/ui/components/ui/input';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import {
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
} from '@nebi/ui/components/ui/tabs';
import { useQueryClient } from '@tanstack/react-query';
import { Eye, EyeOff } from 'lucide-react';
import {
  type FormEvent,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
import { isApiError } from '@/api/errors';
import type { SignIn } from '@/api/server';
import { hostOf, typedHost } from '@/features/server-import/format';
import {
  useCancelSignIn,
  useProbeServer,
  useStartSignIn,
} from '@/hooks/useServer';
import { fieldError } from '@/lib/errors';
import { useConnectWithToken, useSignInStatus } from './hooks';
import { connectErrorText, countdown } from './logic';

type Step = 'url' | 'starting' | 'signin' | 'refused' | 'expired' | 'failed';
type Method = 'browser' | 'token';

interface ConnectDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Sign in again to this server: the dialog skips the Server URL step. */
  reconnectUrl?: string;
}

export function ConnectDialog({
  open,
  onOpenChange,
  reconnectUrl,
}: ConnectDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[520px]">
        {open ? (
          <ConnectSteps
            reconnectUrl={reconnectUrl}
            onClose={() => onOpenChange(false)}
          />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

function ConnectSteps({
  reconnectUrl,
  onClose,
}: {
  reconnectUrl?: string;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const [step, setStep] = useState<Step>(reconnectUrl ? 'starting' : 'url');
  const [typed, setTyped] = useState(reconnectUrl ?? '');
  const [urlError, setUrlError] = useState<string | null>(null);
  const [serverUrl, setServerUrl] = useState(reconnectUrl ?? '');
  const [dummy, setDummy] = useState(false);
  const [signIn, setSignIn] = useState<SignIn | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [method, setMethod] = useState<Method>('browser');

  const probe = useProbeServer();
  const startSignIn = useStartSignIn();
  const cancelSignIn = useCancelSignIn();
  const host = hostOf(serverUrl) || typedHost(typed);

  // Drops the pending sign-in, if there is one. One approved meanwhile is
  // kept by the API (sign_in_approved), so the connection is read again.
  const signInRef = useRef<SignIn | null>(null);
  signInRef.current = signIn;
  const dropSignIn = useCallback(() => {
    const pending = signInRef.current;
    signInRef.current = null;
    setSignIn(null);
    if (!pending?.id) return;
    // mutateAsync: this runs as the dialog unmounts, after which callbacks
    // passed to mutate would not run.
    cancelSignIn.mutateAsync(pending.id).catch((error: unknown) => {
      if (isApiError(error) && error.code === 'sign_in_approved') {
        void queryClient.invalidateQueries();
      }
    });
  }, [cancelSignIn.mutateAsync, queryClient]);

  // Closing the dialog, any way, drops a pending sign-in. closedRef tells a
  // probe or a start that ends after the close that the dialog is gone.
  const dropRef = useRef(dropSignIn);
  dropRef.current = dropSignIn;
  const closedRef = useRef(false);
  useEffect(() => {
    closedRef.current = false;
    return () => {
      closedRef.current = true;
      dropRef.current();
    };
  }, []);

  /** A new code for the server: POST /server/sign-ins. */
  const newCode = async (url: string) => {
    dropSignIn();
    if (closedRef.current) return;
    const started = await startSignIn.mutateAsync(url);
    signInRef.current = started;
    if (closedRef.current) {
      // Closed while it was starting: the API would otherwise poll the
      // identity provider until the code expires.
      dropRef.current();
      return;
    }
    setSignIn(started);
    setMethod('browser');
    setStep('signin');
  };

  /** Probes the server, then starts the sign-in its kind takes. */
  const begin = async (input: string) => {
    setUrlError(null);
    try {
      const info = await probe.mutateAsync(input);
      const url = info.url ?? input;
      setServerUrl(url);
      if (info.auth === 'dummy') {
        setDummy(true);
        setMethod('token');
        setStep('signin');
        return;
      }
      setDummy(false);
      await newCode(url);
    } catch (error) {
      setUrlError(connectErrorText(error, input));
      setStep('url');
    }
  };

  // "Sign in again" starts at once.
  const beganRef = useRef(false);
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs once, on open.
  useEffect(() => {
    if (reconnectUrl && !beganRef.current) {
      beganRef.current = true;
      void begin(reconnectUrl);
    }
  }, []);

  const submitUrl = (event: FormEvent) => {
    event.preventDefault();
    if (!typed.trim()) {
      setUrlError('Enter a server address.');
      return;
    }
    void begin(typed.trim());
  };

  const getNewCode = () => {
    setFailure(null);
    setStep('starting');
    newCode(serverUrl).catch((error) => {
      setFailure(connectErrorText(error, serverUrl));
      setStep('failed');
    });
  };

  // The sign-in, polled while the dialog shows its code.
  const status = useSignInStatus(
    step === 'signin' && signIn ? signIn.id : undefined,
  );
  useEffect(() => {
    if (status.data?.status === 'approved') {
      signInRef.current = null;
      void queryClient.invalidateQueries();
      onClose();
    }
  }, [status.data?.status, queryClient, onClose]);
  useEffect(() => {
    const error = status.error;
    if (!error) return;
    signInRef.current = null;
    setSignIn(null);
    if (isApiError(error) && error.code === 'sign_in_denied') {
      setStep('refused');
    } else if (isApiError(error) && error.code === 'sign_in_expired') {
      setStep('expired');
    } else {
      setFailure(
        isApiError(error) && error.code === 'server_auth_failed'
          ? 'The server didn’t accept the sign-in. Nothing was saved.'
          : connectErrorText(error, serverUrl),
      );
      setStep('failed');
    }
  }, [status.error, serverUrl]);

  if (step === 'url') {
    return (
      <form onSubmit={submitUrl} className="grid gap-4" noValidate>
        <DialogHeader>
          <DialogTitle>Connect server</DialogTitle>
          <DialogDescription>
            You can connect to one server at a time. Your browser opens next to
            sign in.
          </DialogDescription>
        </DialogHeader>
        <FormField label="Server URL" error={urlError}>
          {(control) => (
            <Input
              {...control}
              value={typed}
              onChange={(event) => {
                setTyped(event.target.value);
                setUrlError(null);
              }}
              placeholder="nebi.example.com"
              autoFocus
              spellCheck={false}
              autoComplete="url"
            />
          )}
        </FormField>
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          <Button
            render={<button type="submit" />}
            loading={probe.isPending || startSignIn.isPending}
            loadingText="Connecting…"
          >
            Connect
          </Button>
        </DialogFooter>
      </form>
    );
  }

  if (step === 'refused' || step === 'expired' || step === 'failed') {
    const title =
      step === 'refused'
        ? 'Sign-in refused'
        : step === 'expired'
          ? 'Sign-in code expired'
          : 'Sign-in failed';
    const description =
      step === 'refused'
        ? 'The sign-in was refused in the browser. Nothing was saved.'
        : step === 'expired'
          ? 'The code wasn’t confirmed in time. Nothing was saved.'
          : failure;
    return (
      <div className="grid gap-4">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          <Button onClick={getNewCode}>Get a new code</Button>
        </DialogFooter>
      </div>
    );
  }

  if (step === 'starting') {
    return (
      <div className="grid gap-4">
        <DialogHeader>
          <DialogTitle>Sign in to {host}</DialogTitle>
        </DialogHeader>
        <div className="grid min-h-36 content-center">
          <LoadingState label="Starting the sign-in" className="mt-0" />
        </div>
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
        </DialogFooter>
      </div>
    );
  }

  return (
    <SignInStep
      host={host}
      serverUrl={serverUrl}
      dummy={dummy}
      signIn={signIn}
      method={method}
      onMethodChange={setMethod}
      onExpired={() => {
        dropSignIn();
        setStep('expired');
      }}
      onConnected={() => {
        dropSignIn();
        onClose();
      }}
    />
  );
}

interface SignInStepProps {
  host: string;
  serverUrl: string;
  dummy: boolean;
  signIn: SignIn | null;
  method: Method;
  onMethodChange: (method: Method) => void;
  onExpired: () => void;
  onConnected: () => void;
}

function SignInStep({
  host,
  serverUrl,
  dummy,
  signIn,
  method,
  onMethodChange,
  onExpired,
  onConnected,
}: SignInStepProps) {
  const [token, setToken] = useState('');
  const [shown, setShown] = useState(false);
  const [tokenError, setTokenError] = useState<string | null>(null);
  const tokenRef = useRef('');
  tokenRef.current = token;
  const connect = useConnectWithToken(() => tokenRef.current);

  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!signIn) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [signIn]);
  const left = signIn?.expires_at
    ? new Date(signIn.expires_at).getTime() - now
    : Number.POSITIVE_INFINITY;
  const expired = left <= 0 && method === 'browser';
  useEffect(() => {
    if (expired) onExpired();
  }, [expired, onExpired]);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (method !== 'token' || !token.trim()) return;
    setTokenError(null);
    connect.mutate(serverUrl, {
      onSuccess: () => {
        setToken('');
        onConnected();
      },
      onError: (error) =>
        setTokenError(
          fieldError(error, 'token') ?? connectErrorText(error, serverUrl),
        ),
    });
  };

  const tokenPanel = (
    <>
      <p className="text-foreground text-sm">
        Paste an API token from your organization’s sign-in provider.
      </p>
      <FormField
        label="API token"
        description="Tokens expire quickly."
        error={tokenError}
      >
        {(control) => (
          <div className="relative">
            <Input
              {...control}
              type={shown ? 'text' : 'password'}
              value={token}
              onChange={(event) => {
                setToken(event.target.value);
                setTokenError(null);
              }}
              placeholder="Paste your token"
              autoFocus={method === 'token'}
              autoComplete="off"
              spellCheck={false}
              className="pr-10"
            />
            {!tokenError ? (
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className="absolute top-1/2 right-1 -translate-y-1/2"
                aria-label={shown ? 'Hide token' : 'Show token'}
                aria-pressed={shown}
                onClick={() => setShown((value) => !value)}
              >
                {shown ? (
                  <EyeOff aria-hidden="true" />
                ) : (
                  <Eye aria-hidden="true" />
                )}
              </Button>
            ) : null}
          </div>
        )}
      </FormField>
    </>
  );

  const code = signIn?.user_code ?? '';
  const signInPage =
    signIn?.verification_uri_complete || signIn?.verification_uri || undefined;

  return (
    <form onSubmit={submit} className="grid gap-4" noValidate>
      <DialogHeader>
        <DialogTitle>Sign in to {host}</DialogTitle>
      </DialogHeader>
      {dummy ? (
        <div className="grid min-h-36 content-start gap-4">{tokenPanel}</div>
      ) : (
        <Tabs
          value={method}
          onValueChange={(value) => {
            onMethodChange(value as Method);
            setTokenError(null);
          }}
          className="gap-4"
        >
          <TabsList className="w-full bg-muted">
            <TabsTab value="browser" className="flex-1">
              Browser
            </TabsTab>
            <TabsTab value="token" className="flex-1">
              API token
            </TabsTab>
          </TabsList>
          <TabsPanel
            value="browser"
            className="grid min-h-36 content-start gap-4"
          >
            <p className="text-foreground text-sm">
              Enter this code on the sign-in page in your browser.
            </p>
            <div className="flex items-center justify-center rounded-md bg-muted px-4 py-3">
              <span
                aria-hidden="true"
                className="font-semibold text-2xl text-foreground tracking-[0.15em]"
              >
                {code}
              </span>
              <span className="sr-only">{`Code ${code.split('').join(' ')}`}</span>
            </div>
            <p
              className="flex items-center gap-2 text-muted-foreground text-xs"
              aria-live="off"
            >
              <Spinner className="size-3.5" aria-hidden="true" />
              Waiting for confirmation. The code expires in{' '}
              {Number.isFinite(left) ? countdown(left) : '…'}.
            </p>
          </TabsPanel>
          <TabsPanel
            value="token"
            className="grid min-h-36 content-start gap-4"
          >
            {tokenPanel}
          </TabsPanel>
        </Tabs>
      )}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        {method === 'browser' && !dummy ? (
          <Button
            variant="secondary"
            render={<a href={signInPage} target="_blank" rel="noreferrer" />}
          >
            Open sign-in page
          </Button>
        ) : (
          <Button
            render={<button type="submit" />}
            disabled={!token.trim()}
            loading={connect.isPending}
            loadingText="Signing in…"
          >
            Sign in
          </Button>
        )}
      </DialogFooter>
    </form>
  );
}
