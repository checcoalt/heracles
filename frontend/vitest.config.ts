import { availableParallelism } from 'node:os';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [react()],
  // The settings read docs/ and config.toml: Vite refuses files outside this folder once its importer is cached.
  server: { fs: { allow: ['..'] } },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}', 'build/**/*.test.ts'],
    setupFiles: ['src/test/setup.ts'],
    css: false,
    // Cap parallel jsdom + v8-coverage workers so high-core hosts with modest RAM do not OOM.
    maxWorkers: Math.min(3, availableParallelism()),
    // Page tests type, wait on stand-in requests and navigate; with every worker busy the 5 s
    // default cut some of them short at random.
    testTimeout: 15_000,
  },
});
