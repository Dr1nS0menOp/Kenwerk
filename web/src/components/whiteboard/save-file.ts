// SPDX-License-Identifier: Apache-2.0
// Gives the browser a drawing to save as a file.

/**
 * A type no browser shows. An address of a blob has the origin of Kenwerk, and a browser that shows
 * the file instead of saving it would run what is in it here.
 */
export const FILE_TYPE = 'application/octet-stream';

/** A name that every system takes for a file. */
export function fileNameOf(title: string, extension: string): string {
  const name = title.replace(/[\u0000-\u001f\\/:*?"<>|\s]+/g, ' ').trim();
  return `${name || 'whiteboard'}.${extension}`;
}

export function saveFile(name: string, file: Blob): void {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(file);
  link.download = name;
  link.click();
  URL.revokeObjectURL(link.href);
}

export const saveDrawing = (title: string, drawing: string) =>
  saveFile(fileNameOf(title, 'drawio'), new Blob([drawing], { type: FILE_TYPE }));
