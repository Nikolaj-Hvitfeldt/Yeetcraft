import { Component, type ReactNode } from 'react'
import { getUserFacingErrorMessage } from '../utils/api-error'
import { cn } from '../utils/cn'
import { isChunkLoadError } from './routing/lazy-with-reload'

interface ErrorBoundaryProps {
  children: ReactNode
  /**
   * When this value changes, a caught error is cleared and children render
   * again. The route boundary passes the location key so navigating away from
   * a broken page recovers without a reload.
   */
  resetKey?: unknown
  /** Fill the page (root boundary) or only the content area (route boundary). */
  variant?: 'page' | 'content'
}

interface ErrorBoundaryState {
  hasError: boolean
  error: Error | null
}

const CHUNK_LOAD_MESSAGE =
  'This page could not be loaded. The site may have been updated. Reload to get the latest version.'

/**
 * Error boundary that catches unhandled React errors and renders a fallback UI
 * instead of white-screening.
 */
export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  constructor(props: ErrorBoundaryProps) {
    super(props)
    this.state = { hasError: false, error: null }
  }

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { hasError: true, error }
  }

  componentDidUpdate(prevProps: ErrorBoundaryProps) {
    if (this.state.hasError && !Object.is(prevProps.resetKey, this.props.resetKey)) {
      this.setState({ hasError: false, error: null })
    }
  }

  handleReload = () => {
    window.location.reload()
  }

  render() {
    if (!this.state.hasError) return this.props.children

    const message = isChunkLoadError(this.state.error)
      ? CHUNK_LOAD_MESSAGE
      : getUserFacingErrorMessage(this.state.error)

    return (
      <div
        className={cn(
          'flex items-center justify-center px-4',
          this.props.variant === 'content' ? 'py-4xl' : 'min-h-screen',
        )}
      >
        <div className="max-w-md rounded-md border border-border-subtle bg-surface-base p-8 text-center">
          <h2 className="text-2xl mb-4">Something went wrong</h2>
          <p className="mb-6 text-text-secondary">{message}</p>
          <button
            onClick={this.handleReload}
            className="rounded-sm border border-accent-primary px-6 py-2 font-heading text-sm uppercase tracking-wider text-accent-primary"
          >
            Reload Page
          </button>
        </div>
      </div>
    )
  }
}
