// SPDX-License-Identifier: Apache-2.0
// Joins class names for the components in this folder, copied from shadcn/ui (spec 123). The
// look lives in the semantic classes of the Kenwerk style and callers add only layout
// utilities, so no two classes conflict and nothing needs merging: joining is enough, and no
// package is needed for it (study, 2.3).

/** A class name, or a value that leaves it out. */
export type ClassValue = string | false | null | undefined;

/** Joins the class names in the order given, leaving out the empty ones. */
export function cn(...classes: ClassValue[]): string {
  return classes.filter(Boolean).join(' ');
}
