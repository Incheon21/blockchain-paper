import { Component, type ErrorInfo, type ReactNode } from 'react';
import { translate, type Lang } from '../i18n';

interface Props {
  children: ReactNode;
}
interface State {
  error: Error | null;
}

export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('UI error', error, info.componentStack);
  }

  render() {
    if (!this.state.error) return this.props.children;
    const lang: Lang = document.documentElement.lang === 'en' ? 'en' : 'id';
    return (
      <section className="page narrow" role="alert">
        <h1>{translate(lang, 'error.boundary.title')}</h1>
        <p>{translate(lang, 'error.boundary.body')}</p>
        <button type="button" className="btn" onClick={() => this.setState({ error: null })}>
          {translate(lang, 'common.retry')}
        </button>
      </section>
    );
  }
}
