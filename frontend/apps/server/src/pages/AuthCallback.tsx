import { useEffect } from 'react';
import { useNavigate } from 'react-router-dom';
import { useAuth } from '@/auth/context';
import { FullPageMessage } from '@/components/FullPageMessage';
import { HOME, signInPath } from '@/lib/returnTo';

/**
 * Where the identity provider sends the browser back after a sign-in. It
 * swaps the code for tokens, and replaces itself in the history with the
 * page the user was on, so the code is not left in the address bar.
 */
export default function AuthCallback() {
  const { config, completeSignIn } = useAuth();
  const navigate = useNavigate();

  useEffect(() => {
    if (config.type !== 'oidc') {
      navigate('/login', { replace: true });
      return;
    }
    let active = true;
    completeSignIn(window.location.href).then(
      (returnTo) => {
        if (!active) return;
        try {
          navigate(returnTo, { replace: true });
        } catch {
          // A page the router refuses would leave the user on this one.
          navigate(HOME, { replace: true });
        }
      },
      () => {
        if (active) navigate(signInPath(HOME, 'failed'), { replace: true });
      },
    );
    return () => {
      active = false;
    };
  }, [config.type, completeSignIn, navigate]);

  return <FullPageMessage busy title="Signing in…" />;
}
