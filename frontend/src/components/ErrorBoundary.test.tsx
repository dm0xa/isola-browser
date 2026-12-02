import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { ErrorBoundary, isChunkLoadError } from './ErrorBoundary';

function Boom({ message }: { message: string }): never {
  throw new Error(message);
}

const reload = vi.fn();

beforeEach(() => {
  sessionStorage.clear();
  reload.mockReset();
  vi.spyOn(console, 'error').mockImplementation(() => {});
  vi.stubGlobal('location', { ...window.location, reload });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('isChunkLoadError', () => {
  it('matches the browsers\' dynamic import failures', () => {
    expect(isChunkLoadError(new TypeError('Failed to fetch dynamically imported module: /assets/ViewerPage-x.js'))).toBe(true);
    expect(isChunkLoadError(new TypeError('Importing a module script failed.'))).toBe(true);
    expect(isChunkLoadError(new TypeError('error loading dynamically imported module'))).toBe(true);
    expect(isChunkLoadError(new Error('x is undefined'))).toBe(false);
  });
});

describe('ErrorBoundary', () => {
  it('shows a reload prompt instead of a blank page', () => {
    render(<ErrorBoundary resetKey="/a"><Boom message="x is undefined" /></ErrorBoundary>);
    expect(screen.getByText('Something went wrong on this page.')).toBeTruthy();
    expect(reload).not.toHaveBeenCalled();
  });

  it('reloads once on a stale chunk, not in a loop', () => {
    const msg = 'Failed to fetch dynamically imported module';
    render(<ErrorBoundary resetKey="/a"><Boom message={msg} /></ErrorBoundary>);
    expect(reload).toHaveBeenCalledTimes(1);
    cleanup();
    render(<ErrorBoundary resetKey="/a"><Boom message={msg} /></ErrorBoundary>);
    expect(reload).toHaveBeenCalledTimes(1);
    expect(screen.getByText('isola was updated. Reload to continue.')).toBeTruthy();
  });

  it('with a fallback, contains the failure and never reloads', () => {
    render(
      <div>
        <span>stream</span>
        <ErrorBoundary fallback={null}><Boom message="Failed to fetch dynamically imported module" /></ErrorBoundary>
      </div>,
    );
    expect(screen.getByText('stream')).toBeTruthy();
    expect(reload).not.toHaveBeenCalled();
  });

  it('recovers when the route changes', () => {
    const { rerender } = render(<ErrorBoundary resetKey="/a"><Boom message="bad" /></ErrorBoundary>);
    rerender(<ErrorBoundary resetKey="/b"><span>next page</span></ErrorBoundary>);
    expect(screen.getByText('next page')).toBeTruthy();
  });
});
