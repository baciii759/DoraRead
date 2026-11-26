import { defineConfig } from '@playwright/test';
export default defineConfig({
  testDir: './tests', testMatch: '**/*.spec.mjs', timeout: 60000,
  expect: { timeout: 10000 }, workers: 1, fullyParallel: false,
  reporter: [['list']], outputDir: 'test-results',
});
