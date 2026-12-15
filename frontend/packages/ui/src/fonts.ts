// The fonts of the Nebari design system, self-hosted: the bundler copies
// the font files into each app's build, so no page loads a font from another
// origin and the content security policy keeps font-src at 'self'. Each app
// imports this once from its entry point.
import '@fontsource-variable/geist/index.css';
import '@fontsource/ibm-plex-mono/400.css';
import '@fontsource/ibm-plex-mono/500.css';
