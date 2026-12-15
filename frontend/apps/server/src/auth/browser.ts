// Leaving the page for another site: the identity provider's sign-in or
// end-session page. One object, so tests can watch where the page goes.
export const browser = {
  assign(url: string): void {
    window.location.assign(url);
  },
};
