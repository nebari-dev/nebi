import type { ReactNode } from 'react';

interface PageHeadingProps {
  title: string;
  description?: ReactNode;
}

/** A page's title and the line under it, as the prototype sets them. */
export function PageHeading({ title, description }: PageHeadingProps) {
  return (
    <div className="flex flex-col gap-2">
      <h1 className="font-bold text-3xl text-foreground">{title}</h1>
      {description ? (
        <p className="text-base text-muted-foreground">{description}</p>
      ) : null}
    </div>
  );
}
