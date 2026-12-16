import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}', 'build/**/*.test.ts'],
    setupFiles: ['src/test/setup.ts'],
    css: false,
    // Page tests type, wait on stand-in requests and navigate; with every worker busy the 5 s
    // default cut some of them short at random.
    testTimeout: 15_000,
  },
});
