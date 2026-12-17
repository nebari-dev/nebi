import { CSPProvider } from '@base-ui/react/csp-provider';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '@nebi/ui/fonts';
import './index.css';
import { ThemeProvider } from '@nebi/ui/hooks/theme-provider';
import { basePath } from '@/lib/basePath';
import { THEME_KEY } from '@/lib/preferences';
import { preloadPage, preloadPages } from '@/routes';
import App from './App';

const rootElement = document.getElementById('root');
if (!rootElement) {
  throw new Error('Root element #root was not found');
}

// nebi-web puts the response's style nonce in this meta element; the CSP
// lets in only the inline <style> elements that carry it.
const styleNonce =
  document
    .querySelector('meta[name="csp-style-nonce"]')
    ?.getAttribute('content') || undefined;

const root = createRoot(rootElement);

/** How long the first render waits for its page's code. */
const FIRST_PAGE_MS = 500;

// The page's code first, so the window opens on the page and not on a
// spinner that then makes way for the page's own placeholder.
void Promise.race([
  preloadPage(window.location.pathname, basePath() || '/'),
  new Promise((resolve) => setTimeout(resolve, FIRST_PAGE_MS)),
]).then(() => {
  root.render(
    <StrictMode>
      <CSPProvider nonce={styleNonce}>
        <ThemeProvider storageKey={THEME_KEY}>
          <App />
        </ThemeProvider>
      </CSPProvider>
    </StrictMode>,
  );
  // The other pages' code once the browser is idle. Safari, and so the
  // desktop window on macOS, has no requestIdleCallback.
  if ('requestIdleCallback' in window) {
    window.requestIdleCallback(preloadPages);
  } else {
    setTimeout(preloadPages, 1_000);
  }
});
