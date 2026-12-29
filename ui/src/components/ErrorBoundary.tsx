import { Component, type ErrorInfo, type ReactNode } from "react";
import { MissingChunkError } from "../lib/lazy";
import { Expand } from "./Small";
import { ErrorState } from "./States";

/**
 * ErrorBoundary keeps a page that crashes from taking the menu with it.
 * A part that couldn't be loaded says that instead (lib/lazy.ts has already
 * reloaded once if an upgrade was the reason). `at` is what's shown: going
 * somewhere else starts afresh.
 */
export class ErrorBoundary extends Component<{ at: string; children: ReactNode }, { error?: Error | undefined; at: string }> {
  override state: { error?: Error | undefined; at: string } = { at: this.props.at };

  static getDerivedStateFromError(error: unknown) {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  static getDerivedStateFromProps(props: { at: string }, state: { error?: Error | undefined; at: string }) {
    return props.at === state.at ? null : { at: props.at, error: undefined };
  }

  override componentDidCatch(error: Error, info: ErrorInfo) {
    console.error(error, info.componentStack);
  }

  override render() {
    const { error } = this.state;
    if (!error) return this.props.children;
    const missing = error instanceof MissingChunkError;
    return (
      <>
        <ErrorState
          title={missing ? "This page couldn't be loaded" : "This page stopped working"}
          detail={missing ? "Serendip can't be reached, or it was just upgraded. Reload to try again." : "Nothing was changed. Reload it, or open another page from the menu."}
          action={
            <button type="button" className="button button--primary" onClick={() => window.location.reload()}>
              Reload the page
            </button>
          }
        />
        {!missing && (
          <Expand title="Technical details">
            <p className="mono">{error.message}</p>
          </Expand>
        )}
      </>
    );
  }
}
