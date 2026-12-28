// SPDX-License-Identifier: Apache-2.0
// Asks the drawing editor for all it holds. Words that are being typed stand in an open label until
// the editor's own Save finishes it, so Save, Done and leaving the screen wait for its answer.

/** How long the editor may take to finish a label and give the drawing. */
const ANSWER_MS = 5_000;

export class EditorAnswer {
  private asked: { answer: Promise<boolean>; end: (isGiven: boolean) => void } | null = null;

  /** Whether an answer is on its way, so that a `save` of the frame is that answer. */
  get isAwaited(): boolean {
    return this.asked !== null;
  }

  /**
   * Asks with `send`, which answers whether the editor has a drawing to give. Answers whether all that
   * the editor holds is known now; false when it kept silent. Asking twice waits for the one answer.
   */
  ask(send: () => boolean): Promise<boolean> {
    if (this.asked) return this.asked.answer;
    let end: (isGiven: boolean) => void = () => undefined;
    const answer = new Promise<boolean>((resolve) => {
      const limit = setTimeout(() => end(false), ANSWER_MS);
      end = (isGiven) => {
        clearTimeout(limit);
        this.asked = null;
        resolve(isGiven);
      };
    });
    this.asked = { answer, end };
    if (!send()) end(true);
    return answer;
  }

  /** The editor gave its drawing. */
  given(): void {
    this.asked?.end(true);
  }
}
