// SPDX-License-Identifier: Apache-2.0
// What More offers on a whiteboard only (spec 128, 9 and 18).
import { useTranslation } from 'react-i18next';
import type { PageDetail } from '../../api';
import { IconDownload } from '../icons';
import { MenuItem, MenuSub } from '../menu';

/** The files a whiteboard can be saved as: the drawing itself, or a picture draw.io makes of it. */
export type BoardFormat = 'drawio' | 'svg';
const FORMATS: readonly BoardFormat[] = ['drawio', 'svg'];

/** The downloads, for who may export: the choice is hidden, and protects nothing by itself. */
export function BoardDownloads({
  page,
  onDownload,
  iconSize,
}: {
  page: PageDetail;
  onDownload: (format: BoardFormat) => void;
  iconSize: number;
}) {
  const { t } = useTranslation();
  if (!page.can['space.export']) return null;
  return (
    <MenuSub label={t('whiteboard.download')} icon={<IconDownload size={iconSize} />}>
      {FORMATS.map((format) => (
        <MenuItem key={format} onClick={() => onDownload(format)}>
          {t(`whiteboard.format_${format}`)}
        </MenuItem>
      ))}
    </MenuSub>
  );
}
