import { defineConfig, devices } from '@playwright/test';

const PORT = 5175;

// The journeys run against the app on its sample data, on a port of their own so a dev server
// on 5174 keeps running beside them.
export default defineConfig({
  testDir: 'e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: 0,
  reporter: [['list']],
  // Every worker opens its first page at once on a dev server just started, which on a loaded
  // machine takes tens of seconds.
  timeout: 90_000,
  expect: { timeout: 30_000 },
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    trace: 'on-first-retry',
  },
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } } },
  ],
  webServer: {
    command: `./node_modules/.bin/vite --port ${PORT} --strictPort`,
    url: `http://127.0.0.1:${PORT}/scenarios`,
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
  },
});
