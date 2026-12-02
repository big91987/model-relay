import { render } from '@testing-library/react';
import App from '../src/app/App';
import { ThemeProvider } from '../src/app/theme';

// The shell now requires the single theme owner, exactly as main.tsx mounts
// it. App-level tests share this wrapper instead of duplicating the provider.
export function renderApp() {
  return render(
    <ThemeProvider>
      <App />
    </ThemeProvider>,
  );
}
