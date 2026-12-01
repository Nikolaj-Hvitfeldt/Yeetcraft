import { Component, type ReactNode } from 'react'

interface RootErrorBoundaryProps {
  children: ReactNode
}

interface RootErrorBoundaryState {
  hasError: boolean
}

/**
 * Outermost error boundary, above every provider. Its fallback uses inline
 * styles and no context (theme, router, query client), so it still renders
 * when one of those providers is what threw.
 */
export class RootErrorBoundary extends Component<RootErrorBoundaryProps, RootErrorBoundaryState> {
  state: RootErrorBoundaryState = { hasError: false }

  static getDerivedStateFromError(): RootErrorBoundaryState {
    return { hasError: true }
  }

  handleReload = () => {
    window.location.reload()
  }

  render() {
    if (!this.state.hasError) return this.props.children

    return (
      <div
        role="alert"
        style={{
          minHeight: '100vh',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          padding: '16px',
          backgroundColor: '#0f0a04',
          color: '#ede0c8',
          fontFamily: 'system-ui, sans-serif',
          textAlign: 'center',
        }}
      >
        <div style={{ maxWidth: '28rem' }}>
          <h1 style={{ fontSize: '1.5rem', margin: '0 0 12px' }}>Something went wrong</h1>
          <p style={{ margin: '0 0 20px', opacity: 0.8 }}>
            YeetCraft could not start. Reload the page to try again.
          </p>
          <button
            type="button"
            onClick={this.handleReload}
            style={{
              border: '1px solid #ede0c8',
              borderRadius: '4px',
              background: 'transparent',
              color: 'inherit',
              padding: '8px 24px',
              cursor: 'pointer',
              font: 'inherit',
            }}
          >
            Reload Page
          </button>
        </div>
      </div>
    )
  }
}
