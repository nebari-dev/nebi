import { PageHeading } from '@/components/layout/PageHeading';

/**
 * The server's projects. The list itself is part 5 of
 * https://github.com/nebari-dev/nebi/issues/742; for now the page has its
 * heading only.
 */
export default function Projects() {
  return (
    <main className="flex flex-col gap-5 px-12 py-12">
      <PageHeading
        title="Server projects"
        description="This is a server-only interface: projects can be managed and shared here, but not imported or installed."
      />
    </main>
  );
}
