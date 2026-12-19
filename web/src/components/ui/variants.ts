// SPDX-License-Identifier: Apache-2.0
// Tables of variants with the call shape of class-variance-authority, which shadcn/ui's
// components use, so a copied component changes only its import (spec 123). A few lines of
// our own instead of a package (study, 2.3).
import { cn, type ClassValue } from './cn';

/** For each variant, the class of each of its choices. */
type VariantTable = Record<string, Record<string, string>>;

/** One choice per variant, as a component's props take them; null means the default. */
type Choices<T extends VariantTable> = { [K in keyof T]?: (keyof T[K] & string) | null };

/** A table of variants and the choice each takes when none is given. */
export interface VariantConfig<T extends VariantTable> {
  variants: T;
  defaultVariants?: Choices<T>;
}

/** The props of a variant function, for a component's own props: `VariantProps<typeof buttonVariants>`. */
export type VariantProps<F> = F extends (props?: infer P) => string
  ? Omit<NonNullable<P>, 'className'>
  : never;

/**
 * Makes the function that gives a component its classes: the base, then the class of each
 * chosen variant (or of its default), then the class of the caller. A choice the table does
 * not know adds nothing.
 */
export function variants<T extends VariantTable>(base: string, config: VariantConfig<T>) {
  return (props: Choices<T> & { className?: ClassValue } = {}): string => {
    const chosen = Object.entries(config.variants).map(([name, classes]) => {
      const choice = props[name] ?? config.defaultVariants?.[name];
      return choice == null ? undefined : classes[choice];
    });
    return cn(base, ...chosen, props.className);
  };
}
