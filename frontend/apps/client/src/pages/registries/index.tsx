// The Registries page (/registries): the registries saved on this
// machine, where versions are published and projects imported from. The
// prototype does not build it ("The Registries page isn’t in the
// prototype yet"), so it is built from
// https://github.com/nebari-dev/nebi/issues/740 (part 6) in the visual
// language of the prototype's Server page: the heading and its line, the
// page's actions on the right, a table, and an empty state.
import { Banner } from '@nebi/ui/components/banner';
import { TableSkeleton } from '@nebi/ui/components/loading-skeletons';
import { EmptyState } from '@nebi/ui/components/state-blocks';
import { TriangleAlert } from 'lucide-react';
import { ListPage, PageHeading } from '@/components/layout/PageHeading';
import { QueryState } from '@/components/QueryState';
import { AddRegistryButton } from '@/features/registry-import/AddRegistryDialog';
import { ImportFromRegistryButton } from '@/features/registry-import/ImportFromRegistryDialog';
import { SECRET_STORE_TEXT } from '@/features/registry-import/secretStore';
import { useRegistries } from '@/hooks/useRegistries';
import { RegistriesTable } from './RegistriesTable';

/** The table's columns while it loads. */
const COLUMNS = ['Name', 'Address', 'Username', 'Password', 'Actions'].map(
  (label) => ({ label }),
);

export function Component() {
  const registries = useRegistries();
  const list = registries.data?.registries ?? [];
  return (
    <ListPage>
      <div className="flex items-start justify-between gap-6">
        <PageHeading
          title="Registries"
          description="Where versions are published, and projects imported from"
        />
        {list.length > 0 ? (
          <div className="flex shrink-0 gap-2 pt-2">
            <ImportFromRegistryButton />
            <AddRegistryButton variant="default" />
          </div>
        ) : null}
      </div>
      <QueryState
        query={registries}
        what="the registries"
        loading={
          <TableSkeleton label="Loading the registries" columns={COLUMNS} />
        }
      >
        {(data) => (
          <>
            {data.secret_store === 'none' ? (
              <Banner
                variant="warning"
                icon={<TriangleAlert aria-hidden="true" />}
                title="Passwords can’t be saved on this machine"
                description="It has no keyring Nebi can use. Set NEBI_SECRETS_KEY and start Nebi again to save a password or token. Until then, registries can read public repositories only."
              />
            ) : null}
            {data.registries?.length ? (
              <>
                <RegistriesTable registries={data.registries} />
                {data.secret_store && data.secret_store !== 'none' ? (
                  <p className="text-muted-foreground text-xs">
                    {SECRET_STORE_TEXT[data.secret_store]}
                  </p>
                ) : null}
              </>
            ) : (
              <EmptyState
                title="No registries yet"
                description="Add a registry to publish versions to it and import projects from it."
                actions={
                  <>
                    <AddRegistryButton variant="default" />
                    <ImportFromRegistryButton />
                  </>
                }
              />
            )}
          </>
        )}
      </QueryState>
    </ListPage>
  );
}
