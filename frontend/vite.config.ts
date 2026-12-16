/// <reference types="vitest/config" />
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  // VITE_PORT is only set by scripts/demo-native.sh (DEMO_FRONTEND_PORT) when 5173 is taken.
  server: { port: Number(process.env.VITE_PORT) || 5173, strictPort: true },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
  },
});
