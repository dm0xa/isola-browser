import React from 'react';

const RELOADED_AT_KEY = 'isola_chunk_reload_at';

// After a redeploy an open tab still references the old hashed chunks, which 404.
export function isChunkLoadError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err);
  return /dynamically imported module|Importing a module script failed|Failed to fetch module|error loading dynamically/i.test(msg);
}

interface Props {
  resetKey?: string;
  // Set for a part of a page: render this instead and never reload the page.
  fallback?: React.ReactNode;
  children: React.ReactNode;
}

interface State {
  error: unknown;
}

export class ErrorBoundary extends React.Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: unknown): State {
    return { error };
  }

  componentDidCatch(error: unknown) {
    console.error('[isola] render error', error);
    if (this.props.fallback !== undefined || !isChunkLoadError(error)) return;
    // Reload to pick up the new index.html, but not in a loop if the chunk is really gone.
    try {
      const last = Number(sessionStorage.getItem(RELOADED_AT_KEY) || 0);
      if (Date.now() - last < 10_000) return;
      sessionStorage.setItem(RELOADED_AT_KEY, String(Date.now()));
    } catch {
      return;
    }
    window.location.reload();
  }

  componentDidUpdate(prev: Props) {
    if (this.state.error !== null && prev.resetKey !== this.props.resetKey) {
      this.setState({ error: null });
    }
  }

  render() {
    if (this.state.error === null) return this.props.children;
    if (this.props.fallback !== undefined) return this.props.fallback;
    const chunk = isChunkLoadError(this.state.error);
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3 bg-zinc-200 px-6 text-center text-sm text-zinc-700 dark:bg-gray-950 dark:text-gray-300">
        <p>{chunk ? 'isola was updated. Reload to continue.' : 'Something went wrong on this page.'}</p>
        <button
          onClick={() => window.location.reload()}
          className="rounded border border-zinc-400 px-3 py-1 hover:bg-zinc-300 dark:border-gray-700 dark:hover:bg-gray-800"
        >
          Reload
        </button>
      </div>
    );
  }
}

