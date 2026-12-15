import { Button } from '@nebi/ui/components/ui/button';
import { Link } from 'react-router-dom';
import { PageHeading } from '@/components/layout/PageHeading';

/** Any path of the app that is no page. */
export default function NotFound() {
  return (
    <main className="flex flex-col gap-5 px-12 py-12">
      <PageHeading
        title="Page not found"
        description="There is no page at this address."
      />
      <div>
        <Button variant="secondary" render={<Link to="/projects" />}>
          Go to server projects
        </Button>
      </div>
    </main>
  );
}
