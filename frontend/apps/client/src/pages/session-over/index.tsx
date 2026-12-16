// The page that replaces the app once the API answered 401: nebi-web was
// restarted, so this tab's session cookie no longer matches its new token
// (assumption 23 of https://github.com/nebari-dev/nebi/issues/740). The
// way back is the new sign-in address nebi-web printed; nothing here
// retries, since every request would be refused the same way.
export function SessionOver() {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-3 bg-canvas px-6 text-center">
      <h1 className="font-semibold text-foreground text-xl leading-7">
        This session has ended
      </h1>
      <p className="max-w-md text-muted-foreground-strong text-sm">
        Nebi was restarted, so this page can no longer reach it. Open the
        address Nebi printed when it started, in a new tab.
      </p>
    </main>
  );
}
