// Project-owned lint gate for the console feature that shipped with two real
// ESLint findings. The reviewed G112 receipt did not include its original
// ESLint entry, so this file is the fixed, reproducible replacement: pinned
// versions in package.json/package-lock.json, a minimal range that still sees
// both original findings, and no rule relaxation. Warnings fail the gate via
// `--max-warnings 0`.
import reactHooks from 'eslint-plugin-react-hooks';
import tseslint from 'typescript-eslint';

export default tseslint.config({
  files: ['web/src/features/speech-design.tsx'],
  languageOptions: {
    parser: tseslint.parser,
    ecmaVersion: 'latest',
    sourceType: 'module',
    parserOptions: {
      ecmaFeatures: { jsx: true },
    },
  },
  linterOptions: {
    // Keep the unused inline disable directive visible: it is one of the
    // findings this entry must report, not silently tolerate.
    reportUnusedDisableDirectives: 'warn',
  },
  plugins: {
    '@typescript-eslint': tseslint.plugin,
    'react-hooks': reactHooks,
  },
  rules: {
    // Both of the original findings must stay visible here.
    'no-control-regex': 'error',
    'no-unused-vars': 'off',
    '@typescript-eslint/no-unused-vars': [
      'error',
      { argsIgnorePattern: '^_', varsIgnorePattern: '^_', caughtErrors: 'none' },
    ],
    // The plugin must be registered so the existing inline directives resolve;
    // it does not replace the two findings above.
    'react-hooks/exhaustive-deps': 'error',
  },
});
