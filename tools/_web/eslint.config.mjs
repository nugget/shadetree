import js from '@eslint/js';
import globals from 'globals';

export default [
  js.configs.recommended,
  {
    files: ['internal/api/{app,signin}/**/*.js'],
    languageOptions: {globals: globals.browser},
  },
  {
    files: ['scripts/browser/*.mjs', 'tools/_web/*.mjs'],
    languageOptions: {globals: globals.nodeBuiltin},
  },
];
