import { CSPProvider } from '@base-ui/react/csp-provider';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '@nebi/ui/fonts';
import './index.css';
import { ThemeProvider } from '@nebi/ui/hooks/theme-provider';
import { THEME_KEY } from '@/lib/preferences';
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

createRoot(rootElement).render(
  <StrictMode>
    <CSPProvider nonce={styleNonce}>
      <ThemeProvider storageKey={THEME_KEY}>
        <App />
      </ThemeProvider>
    </CSPProvider>
  </StrictMode>,
);
