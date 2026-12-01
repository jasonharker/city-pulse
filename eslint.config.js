import { defineConfig } from 'eslint/config';
import js from '@eslint/js';
import globals from 'globals';

export default defineConfig([
  { ignores: ['internal/web/static/leaflet.js'] }, // vendored and minified
  js.configs.recommended,
  {
    files: ['internal/web/static/map.js'],
    languageOptions: { sourceType: 'script', globals: { ...globals.browser, L: 'readonly' } },
  },
  { files: ['eslint.config.js'], languageOptions: { globals: globals.node } },
]);
