/**
 * Layer rules of the frontend: the catalog never knows the app, features sit between the catalog
 * and the screens, and a screen uses the catalog's public entry and no other screen.
 */
module.exports = {
  forbidden: [
    {
      name: 'components-stay-generic',
      comment: 'The catalog imports only hooks, icons, styles and other catalog components.',
      severity: 'error',
      from: { path: '^src/components/' },
      to: { path: '^src/(app|screens|api|domain|state|features)/' },
    },
    {
      name: 'screens-use-the-catalog-entry',
      comment: 'Screens import components through src/components/index.ts, never a file inside one.',
      severity: 'error',
      from: { path: '^src/screens/' },
      to: { path: '^src/components/[^/]+/' },
    },
    {
      name: 'nobody-imports-the-app',
      severity: 'error',
      from: { pathNot: '^src/(app/|main\\.tsx)' },
      to: { path: '^src/app/' },
    },
    {
      name: 'features-stay-below-screens',
      comment: 'A feature is shared by screens; it never reaches into one, nor into the app.',
      severity: 'error',
      from: { path: '^src/features/' },
      to: { path: '^src/(screens|app)/' },
    },
    {
      name: 'screens-do-not-share-code',
      comment:
        'A screen imports its own folder only; what two screens need lives in src/features. The showcase demos every screen, a routing test crosses two, and sample data stays reachable until the API layer replaces it.',
      severity: 'error',
      from: { path: '^src/screens/([^/]+)/', pathNot: ['^src/screens/showcase/', '\\.test\\.tsx?$'] },
      to: {
        path: '^src/screens/[^/]+/',
        pathNot: ['^src/screens/$1/', '/sample[A-Z][A-Za-z]*\\.tsx?$'],
      },
    },
    {
      name: 'production-does-not-import-tests',
      comment: 'Test helpers and test data are for tests and stories.',
      severity: 'error',
      from: {
        pathNot:
          '(\\.test\\.tsx?|\\.stories\\.tsx|/testing\\.tsx|/testData\\.ts|^src/test/|/sample[A-Z][A-Za-z]*\\.tsx?)$',
      },
      to: { path: '(^src/test/|/testing\\.tsx$|/testData\\.ts$|\\.test\\.tsx?$)' },
    },
    { name: 'no-circular', severity: 'error', from: {}, to: { circular: true } },
  ],
  options: {
    doNotFollow: { path: 'node_modules' },
    tsConfig: { fileName: 'tsconfig.app.json' },
    tsPreCompilationDeps: true,
  },
};
