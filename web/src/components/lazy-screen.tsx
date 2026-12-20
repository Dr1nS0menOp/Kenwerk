// SPDX-License-Identifier: Apache-2.0
import { Component, lazy, Suspense, type ComponentType, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ChunkLoadError, loadChunk } from '../chunk-load';
import { Loading } from './ui';

/** The note that stands where a part of the app could not be fetched, with the way out. */
function PartNotLoaded() {
  const { t } = useTranslation();
  return (
    <main id="main" className="plain reading">
      <p role="alert">{t('site.partNotLoaded')}</p>
      <button type="button" className="primary" onClick={() => window.location.reload()}>
        {t('site.reload')}
      </button>
    </main>
  );
}

/**
 * Catches a part of the app that could not be fetched and shows PartNotLoaded in its place. Any
 * other error goes on to the parent: a mistake in the code is not hidden behind a reload.
 */
class ChunkBoundary extends Component<{ children: ReactNode }, { error: unknown }> {
  override state = { error: undefined as unknown };

  static getDerivedStateFromError(error: unknown) {
    return { error };
  }

  override render() {
    const { error } = this.state;
    if (error === undefined) return this.props.children;
    if (error instanceof ChunkLoadError) return <PartNotLoaded />;
    throw error;
  }
}

/**
 * A screen that is fetched when it is first shown, in a chunk of its own (spec 124, BW1): `load`
 * is the dynamic import of its module, and `pick` names the component in it. The
 * top bar and the rest of the frame stay while it loads, and a failed fetch leaves a note and a
 * Reload button there, not a blank app.
 */
export function lazyScreen<Module, Props extends object>(
  load: () => Promise<Module>,
  pick: (loaded: Module) => ComponentType<Props>,
) {
  const Screen = lazy(() => loadChunk(load).then((loaded) => ({ default: pick(loaded) })));
  return function LazyScreen(props: Props) {
    return (
      <ChunkBoundary>
        <Suspense fallback={<Loading />}>
          <Screen {...props} />
        </Suspense>
      </ChunkBoundary>
    );
  };
}
