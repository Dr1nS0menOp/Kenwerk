// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { variants, type VariantProps } from './variants';

const buttonVariants = variants('cn-button', {
  variants: {
    variant: { primary: 'cn-button-primary', quiet: 'cn-button-quiet' },
    size: { sm: 'cn-button-size-sm', md: 'cn-button-size-md' },
  },
  defaultVariants: { variant: 'primary', size: 'md' },
});

describe('variants', () => {
  it('leaves out a choice the table does not know, instead of writing a class without a style', () => {
    const props = { variant: 'loud' } as unknown as VariantProps<typeof buttonVariants>;
    expect(buttonVariants(props)).toBe('cn-button cn-button-size-md');
  });

  it('leaves out a variant that has neither a choice nor a default', () => {
    const plain = variants('cn-badge', { variants: { tone: { info: 'cn-badge-info' } } });
    expect(plain()).toBe('cn-badge');
  });

  it('uses the defaults when nothing is chosen', () => {
    expect(buttonVariants()).toBe('cn-button cn-button-primary cn-button-size-md');
  });

  it('puts each chosen variant after the base, and the class of the caller last', () => {
    expect(buttonVariants({ variant: 'quiet', size: 'sm', className: 'ms-2' })).toBe(
      'cn-button cn-button-quiet cn-button-size-sm ms-2',
    );
  });

  it('falls back to the default when a choice is null', () => {
    expect(buttonVariants({ variant: null })).toBe('cn-button cn-button-primary cn-button-size-md');
  });
});
