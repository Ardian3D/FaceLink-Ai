import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './tests',
  use: { baseURL: 'http://127.0.0.1:4178', viewport:{ width:1440,height:900 },
    channel:process.env.FACELINK_BROWSER_CHANNEL || undefined },
  webServer: [
    { command:'npm run preview', url:'http://127.0.0.1:4178', reuseExistingServer:false },
    { command:'npx vite --host 127.0.0.1 --port 5179 --strictPort --bypass-lock', url:'http://127.0.0.1:5179', reuseExistingServer:false,
      env:{ VITE_LIVE_TELEMETRY_ENABLED:'true', VITE_API_BASE_URL:'https://facelink-test.invalid' } },
  ],
})
