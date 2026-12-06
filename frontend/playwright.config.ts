import { defineConfig, devices } from '@playwright/test';

/*
 * End-to-end tests: the production build, served by the real backend, in
 * the engines riders use. `npm run e2e` builds both first (AGENTS.md, Tests).
 */
export default defineConfig({
  testDir: 'e2e',
  testMatch: '*.e2e.ts',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: 'http://127.0.0.1:8092',
    trace: 'retain-on-failure',
  },
  projects: [
    { name: 'desktop', use: devices['Desktop Chrome'] },
    { name: 'android', use: devices['Pixel 7'] },
    // WebKit, Safari's engine: where iPhones differ.
    { name: 'iphone', use: devices['iPhone 15'] },
  ],
  webServer: {
    command: 'sh e2e/backend.sh',
    url: 'http://127.0.0.1:8092/api/health',
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
});
