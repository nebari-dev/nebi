// The project page on its first load: its frame, the project's name when the
// projects list had it, and bars where the versions and the selected
// version go, so nothing moves when they come.
import { LoadingRegion } from '@nebi/ui/components/loading-skeletons';
import { Skeleton } from '@nebi/ui/components/ui/skeleton';
import { Breadcrumb } from './ui';

const ROWS = [0, 1, 2, 3, 4];

export function ProjectSkeleton({ name }: { name: string | undefined }) {
  return (
    <main className="flex min-h-[560px] flex-1 flex-col gap-6 px-9 pt-9">
      <div className="flex flex-col gap-1.5">
        <Breadcrumb items={[['Projects', '/projects'], [name ?? 'Project']]} />
        <div className="flex h-9 items-center">
          {name ? (
            <h1 className="truncate font-bold text-3xl text-foreground">
              {name}
            </h1>
          ) : (
            <Skeleton className="delayed-appear h-8 w-64" />
          )}
        </div>
        <div className="flex h-6 items-center">
          <Skeleton className="delayed-appear w-72" />
        </div>
      </div>
      <LoadingRegion
        label="Loading the project"
        className="flex min-h-0 flex-1 items-stretch gap-4"
      >
        <div className="flex w-[374px] shrink-0 flex-col gap-3">
          <div className="flex h-8 items-center font-semibold text-base text-foreground">
            Versions
          </div>
          <Skeleton className="h-[34px] rounded-md" />
          {ROWS.map((row) => (
            <Skeleton key={row} className="h-[60px] rounded-md" />
          ))}
        </div>
        <div className="w-px shrink-0 bg-border" />
        <div className="flex min-w-0 flex-1 flex-col gap-4">
          <Skeleton className="h-7 w-64" />
          <Skeleton className="w-80" />
          <Skeleton className="h-8 w-[420px] rounded-md" />
          <hr className="border-border" />
          <SpecBars />
        </div>
      </LoadingRegion>
    </main>
  );
}

function SpecBars() {
  return (
    <>
      <Skeleton className="w-72" />
      <Skeleton className="w-56" />
      <Skeleton shape="block" className="h-64" />
    </>
  );
}

/** The environment specification of a version on its first load. */
export function SpecSkeleton() {
  return (
    <LoadingRegion
      label="Loading the specification"
      className="flex flex-col gap-4"
    >
      <SpecBars />
    </LoadingRegion>
  );
}
