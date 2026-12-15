import path from 'node:path';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// make dev-server runs nebi-server on this port with auth.type dummy, and
// this dev server proxies the API to it, so the page and the API share an
// origin as they do when nebi-server serves the built app.
const backendPort = process.env.NEBI_SERVER_PORT || '8460';

export default defineConfig({
  plugins: [react()],
  envDir: '../..',
  publicDir: '../../public',
  resolve: { alias: { '@': path.resolve(__dirname, './src') } },
  build: { outDir: '../../dist/server', emptyOutDir: true },
  experimental: {
    // nebi-server rewrites the URLs of index.html and the CSS under
    // server.base_path; an asset a module imports (an image, say) gets its
    // URL at run time instead, from the base path the server injects.
    renderBuiltUrl(filename, { hostType }) {
      if (hostType !== 'js') return undefined;
      return {
        runtime: `(window.__NEBI_BASE_PATH__||"")+${JSON.stringify(`/${filename}`)}`,
      };
    },
  },
  server: {
    port: 8461,
    proxy: {
      '/api': { target: `http://localhost:${backendPort}`, changeOrigin: true },
    },
  },
});
