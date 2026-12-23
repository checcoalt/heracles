import { forwardRef } from 'react';
import type { LucideIcon, LucideProps } from 'lucide-react';
import type { SimpleIcon } from 'simple-icons';

/** The prefix of a stored logo name ("si:docker"), which keeps logo slugs apart from Lucide names. */
export const BRAND_PREFIX = 'si:';

/**
 * A Simple Icons logo as an icon component with the same props as a Lucide icon, so every slot
 * that takes an icon takes a logo too. The glyph is filled with the text color and inset to the
 * optical size of a Lucide outline icon.
 */
export function brandIcon(icon: Pick<SimpleIcon, 'title' | 'path'>): LucideIcon {
  const Logo = forwardRef<SVGSVGElement, LucideProps>(function Logo(
    { size = 24, color = 'currentColor', children, ...rest },
    ref,
  ) {
    return (
      <svg
        ref={ref}
        xmlns="http://www.w3.org/2000/svg"
        viewBox="-1.5 -1.5 27 27"
        width={size}
        height={size}
        {...rest}
        fill={color}
        stroke="none"
      >
        <path d={icon.path} />
        {children}
      </svg>
    );
  });
  Logo.displayName = `${icon.title} logo`;
  return Logo as LucideIcon;
}
