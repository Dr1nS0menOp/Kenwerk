// SPDX-License-Identifier: Apache-2.0
// Zooming a canvas in steps (PLT-140, PLT-167): out, the percentage, in, and Fit, which shows the
// whole picture. Each step is a class, because the design check allows no inline style (D12).
import { useTranslation } from 'react-i18next';
import { IconZoomIn, IconZoomOut } from './icons';
import { nextZoom, ZOOM_MAX, ZOOM_MIN, type Zoom } from './zoom';

const ICON_SIZE = 18;

export function ZoomControl({
  zoom,
  onChange,
  onFit,
}: {
  zoom: Zoom;
  onChange: (next: Zoom) => void;
  onFit: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="zoom-control" role="group" aria-label={t('zoom.label')}>
      <button
        type="button"
        className="icon"
        aria-label={t('zoom.out')}
        title={t('zoom.out')}
        disabled={zoom <= ZOOM_MIN}
        onClick={() => onChange(nextZoom(zoom, -1))}
      >
        <IconZoomOut size={ICON_SIZE} />
      </button>
      <output className="zoom-value" aria-live="polite">
        {t('zoom.percent', { value: zoom })}
      </output>
      <button
        type="button"
        className="icon"
        aria-label={t('zoom.in')}
        title={t('zoom.in')}
        disabled={zoom >= ZOOM_MAX}
        onClick={() => onChange(nextZoom(zoom, 1))}
      >
        <IconZoomIn size={ICON_SIZE} />
      </button>
      <button type="button" className="zoom-fit" title={t('zoom.fitHelp')} onClick={onFit}>
        {t('zoom.fit')}
      </button>
    </div>
  );
}
