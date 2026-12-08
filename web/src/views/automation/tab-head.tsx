// SPDX-License-Identifier: Apache-2.0
// The sub-heading every tab of the Automation screen starts with (PLT-108): its name at the start
// of its own line, and the controls of that tab at the end of the same line.
import type { ReactNode } from 'react';

export function TabHead({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="tab-head">
      <h2>{title}</h2>
      {children && <div className="tab-controls">{children}</div>}
    </div>
  );
}
