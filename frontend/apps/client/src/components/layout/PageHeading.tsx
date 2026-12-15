import type { ReactNode } from 'react';

interface PageHeadingProps {
  title: string;
  description?: ReactNode;
}

/** A list page's title and the line under it, as the prototype sets them. */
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

/** The main element of a list page: Projects, Server, Registries, Jobs. */
export function ListPage({ children }: { children: ReactNode }) {
  return <main className="flex flex-col gap-5 px-12 py-12">{children}</main>;
}

/** The main element of a detail page: a project, a version, a job. */
export function DetailPage({ children }: { children: ReactNode }) {
  return <main className="flex flex-col gap-6 px-9 py-9">{children}</main>;
}
