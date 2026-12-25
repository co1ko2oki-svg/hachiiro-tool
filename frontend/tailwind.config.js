/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  darkMode: 'class',
  theme: {
    extend: {
      colors: {
        canvas: '#06080B',
        raised: '#0B0F15',
        overlay: '#111722',
        line: {
          DEFAULT: '#1B2434',
          strong: '#29374E',
        },
        brand: {
          DEFAULT: '#10B981',
          hover: '#059669',
          muted: 'rgba(16, 185, 129, 0.14)',
          text: '#6EE7B7',
        },
        cyber: {
          DEFAULT: '#22D3EE',
          muted: 'rgba(34, 211, 238, 0.14)',
        },
      },
      fontFamily: {
        display: ['"Be Vietnam Pro"', '-apple-system', 'BlinkMacSystemFont', 'Segoe UI', 'sans-serif'],
        sans: ['"Be Vietnam Pro"', '-apple-system', 'BlinkMacSystemFont', 'Segoe UI', 'sans-serif'],
        mono: ['"IBM Plex Mono"', 'Consolas', 'ui-monospace', 'monospace'],
      },
      fontSize: {
        '2xs': ['11px', '16px'],
      },
      maxWidth: {
        page: '1240px',
      },
    },
  },
  plugins: [],
};
