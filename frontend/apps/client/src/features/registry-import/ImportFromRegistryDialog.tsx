// "Import from registry": brings a project in from an environment
// published to a registry (POST /projects/import-from-registry, a
// registry_import job). Not in the prototype ("Import from registry isn’t
// in the prototype yet"): built in the visual language of its import
// dialogs (c24 to c27: a project name, then Cancel and the import buttons).
//
// The address is picked from a saved registry's repositories and tags
// (GET /registries/{id}/repositories and /tags), typed where the registry
// cannot be browsed, or typed whole for a registry that is not saved,
// which is then read with the saved registry for its host or anonymously.
// Before anything is created, GET /registry-bundles/inspect reads what the
// address holds, says what is wrong with it at the field, and offers the
// bundle's name as the project name, which GET /projects/validate-name
// checks. Several saved registries for one host (ambiguous_registry) are
// offered to choose from, and stay offered until the address changes, so
// another can be chosen when the one picked fails.
import { Banner } from '@nebi/ui/components/banner';
import { FormField } from '@nebi/ui/components/form-field';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@nebi/ui/components/ui/dialog';
import { Input } from '@nebi/ui/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@nebi/ui/components/ui/select';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import { TriangleAlert } from 'lucide-react';
import { useEffect, useState } from 'react';
import { ApiError } from '@/api/errors';
import type { BundleInfo, Registry } from '@/api/registries';
import { useValidateName } from '@/hooks/useProjects';
import {
  useInspectBundle,
  useRegistries,
  useRepositories,
  useRepositoryTags,
} from '@/hooks/useRegistries';
import { errorText, fieldError } from '@/lib/errors';
import { useImportProject } from './hooks';
import { useDebounced } from './useDebounced';

/** An entry of the candidates of ambiguous_registry (api.RegistryCandidate). */
interface Candidate {
  id?: string;
  name?: string;
}

/** The value of the Registry select for an address typed whole. */
const OTHER = 'other';

// The refusals of import that are about the address, shown at it.
const ADDRESS_CODES = new Set([
  'invalid_reference',
  'reference_not_found',
  'not_nebi_bundle',
  'registry_denied',
  'registry_auth_failed',
  'registry_unreachable',
  'bundle_too_large',
  'bundle_corrupt',
  'not_found',
]);

const onAddress = (error: unknown) =>
  error instanceof ApiError && ADDRESS_CODES.has(error.code);

function candidatesOf(error: unknown): Candidate[] {
  if (!(error instanceof ApiError) || error.code !== 'ambiguous_registry') {
    return [];
  }
  const list = error.details.candidates;
  return Array.isArray(list) ? (list as Candidate[]) : [];
}

/** The dialog's content, inside a <Dialog> whose trigger opens it. */
function ImportFromRegistryDialogContent({ onDone }: { onDone: () => void }) {
  return (
    <DialogContent className="max-w-[520px]">
      <DialogHeader>
        <DialogTitle>Import from registry</DialogTitle>
        <DialogDescription>
          Bring in a project from an environment published to a registry.
        </DialogDescription>
      </DialogHeader>
      <ImportForm onDone={onDone} />
    </DialogContent>
  );
}

function ImportForm({ onDone }: { onDone: () => void }) {
  const registries = useRegistries();
  const saved = registries.data?.registries ?? [];
  const [choice, setChoice] = useState<string | null>(null);
  const registryId = choice ?? saved[0]?.id ?? OTHER;
  const registry = saved.find((r) => r.id === registryId);

  const [address, setAddress] = useState({ reference: '', ready: false });
  const [picked, setPicked] = useState<string | undefined>(undefined);
  const [name, setName] = useState('');
  const [nameEdited, setNameEdited] = useState(false);

  const reference = useDebounced(address.reference.trim(), 400);
  const settled = reference === address.reference.trim();
  const query = {
    reference,
    registry_id: registry?.id ?? picked,
  };
  const inspect = useInspectBundle(query, address.ready && reference !== '');
  const bundle = settled ? inspect.data : undefined;
  const importProject = useImportProject();
  const inspectCandidates = candidatesOf(inspect.error);
  const fresh = [...inspectCandidates, ...candidatesOf(importProject.error)];
  // Picking a candidate asks again with its ID, which answers no
  // candidates: the list is kept for the address it was given for.
  const typedReference = address.reference.trim();
  const [kept, setKept] = useState<{
    reference: string;
    candidates: Candidate[];
  }>({ reference: '', candidates: [] });
  const freshIds = fresh.map((c) => c.id).join('\n');
  if (
    settled &&
    fresh.length > 0 &&
    (kept.reference !== typedReference ||
      kept.candidates.map((c) => c.id).join('\n') !== freshIds)
  ) {
    setKept({ reference: typedReference, candidates: fresh });
  }
  const candidates =
    fresh.length > 0
      ? fresh
      : kept.reference === typedReference
        ? kept.candidates
        : [];

  // The bundle's name is the project name until the user types one.
  useEffect(() => {
    if (bundle?.name && !nameEdited) setName(bundle.name);
  }, [bundle?.name, nameEdited]);

  const validate = useValidateName(name.trim());
  const nameError =
    fieldError(importProject.error, 'name') ??
    (validate.isError ? fieldError(validate.error, 'name') : undefined);
  const addressError =
    (onAddress(importProject.error)
      ? errorText(importProject.error)
      : undefined) ??
    (settled && inspect.isError && inspectCandidates.length === 0
      ? errorText(inspect.error)
      : undefined);
  const otherError =
    importProject.error &&
    !onAddress(importProject.error) &&
    !fieldError(importProject.error, 'name') &&
    candidatesOf(importProject.error).length === 0
      ? importProject.error
      : undefined;

  const canImport =
    !!bundle && name.trim() !== '' && !nameError && !validate.isFetching;

  const start = (install: boolean) => {
    const projectName = name.trim();
    importProject.mutate(
      {
        reference: address.reference.trim(),
        registry_id: registry?.id ?? picked,
        name: projectName,
        install,
      },
      { onSuccess: () => onDone() },
    );
  };
  const changeAddress = (next: { reference: string; ready: boolean }) => {
    setAddress(next);
    // A registry picked for another address is not this one's.
    if (next.reference.trim() !== typedReference) setPicked(undefined);
    if (importProject.error) importProject.reset();
  };

  return (
    <form
      className="flex flex-col gap-4"
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        if (canImport) start(true);
      }}
    >
      <FormField label="Registry">
        {(control) => (
          <RegistrySelect
            control={control}
            registries={saved}
            value={registryId}
            withOther
            onChange={(value) => {
              setChoice(value);
              setPicked(undefined);
              changeAddress({ reference: '', ready: false });
            }}
          />
        )}
      </FormField>
      {registry ? (
        <BrowsedAddress
          key={registry.id}
          registry={registry}
          error={addressError}
          onChange={changeAddress}
        />
      ) : (
        <FormField
          label="Address"
          description="The whole reference, such as ghcr.io/nebari-dev/my-env:a3f9c1b."
          error={addressError}
        >
          {(control) => (
            <Input
              {...control}
              value={address.reference}
              onChange={(event) =>
                changeAddress({
                  reference: event.target.value,
                  ready: event.target.value.trim() !== '',
                })
              }
              placeholder="ghcr.io/nebari-dev/my-env:a3f9c1b"
              autoComplete="off"
              spellCheck={false}
            />
          )}
        </FormField>
      )}
      {candidates.length > 0 ? (
        <FormField
          label="Read with"
          description="More than one saved registry has this host. Choose which one signs in."
        >
          {(control) => (
            <RegistrySelect
              control={control}
              registries={candidates}
              value={picked ?? ''}
              onChange={setPicked}
            />
          )}
        </FormField>
      ) : null}
      {address.ready && inspect.isFetching && !bundle ? (
        <p className="flex items-center gap-2 text-muted-foreground text-sm">
          <Spinner size="sm" aria-hidden="true" role="presentation" />
          Reading the environment…
        </p>
      ) : null}
      {bundle ? <BundleCard bundle={bundle} /> : null}
      {bundle ? (
        <FormField label="Project name" error={nameError}>
          {(control) => (
            <Input
              {...control}
              value={name}
              onChange={(event) => {
                setName(event.target.value);
                setNameEdited(true);
                if (importProject.error) importProject.reset();
              }}
              autoComplete="off"
              spellCheck={false}
            />
          )}
        </FormField>
      ) : null}
      {otherError ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title="The project wasn’t imported"
          description={errorText(otherError)}
        />
      ) : null}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          type="button"
          variant="secondary"
          disabled={!canImport}
          loading={
            importProject.isPending &&
            importProject.variables?.install === false
          }
          onClick={() => start(false)}
        >
          Import
        </Button>
        <Button
          render={<button type="submit" />}
          disabled={!canImport}
          loading={
            importProject.isPending && importProject.variables?.install === true
          }
        >
          Import and install
        </Button>
      </DialogFooter>
    </form>
  );
}

function RegistrySelect({
  control,
  registries,
  value,
  withOther,
  onChange,
}: {
  control: { id: string };
  registries: readonly { id?: string; name?: string; host?: string }[];
  value: string;
  /** Offer "Another registry, by its address" after the saved ones. */
  withOther?: boolean;
  onChange: (value: string) => void;
}) {
  const items = registries.map((r) => ({
    value: r.id ?? '',
    label: r.host ? `${r.name} (${r.host})` : (r.name ?? ''),
  }));
  if (withOther) {
    items.push({ value: OTHER, label: 'Another registry, by its address' });
  }
  return (
    <Select
      items={items}
      value={value || null}
      onValueChange={(next) => onChange(String(next ?? ''))}
    >
      <SelectTrigger id={control.id}>
        <SelectValue placeholder="Choose a registry" />
      </SelectTrigger>
      <SelectContent>
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/**
 * A saved registry's address, from its repositories and their tags, or
 * typed where the registry cannot list them (browse_unsupported, or a
 * listing that failed: its reason shows at the field).
 */
function BrowsedAddress({
  registry,
  error,
  onChange,
}: {
  registry: Registry;
  error?: string;
  onChange: (address: { reference: string; ready: boolean }) => void;
}) {
  const id = registry.id ?? '';
  const repositories = useRepositories(id);
  const [repository, setRepository] = useState('');
  const [tag, setTag] = useState('');
  const typedRepository = repositories.isError;
  // A typed repository is not listed: its tag is typed too.
  const tags = useRepositoryTags(id, typedRepository ? '' : repository.trim());
  const typedTag = typedRepository || tags.isError;

  const set = (nextRepository: string, nextTag: string) => {
    setRepository(nextRepository);
    setTag(nextTag);
    const repo = nextRepository.trim();
    const t = nextTag.trim();
    onChange({
      reference: repo && t ? `${registry.host}/${repo}:${t}` : '',
      ready: !!repo && !!t,
    });
  };

  const repositoryHint = typedRepository
    ? repositories.error instanceof ApiError &&
      repositories.error.code === 'browse_unsupported'
      ? errorText(repositories.error)
      : undefined
    : repositories.data?.truncated
      ? 'Only the first 1,000 are listed. Choose Another registry to type an address.'
      : undefined;
  const repositoryError =
    typedRepository &&
    !(
      repositories.error instanceof ApiError &&
      repositories.error.code === 'browse_unsupported'
    )
      ? errorText(repositories.error)
      : undefined;

  return (
    <>
      <FormField
        label="Repository"
        description={repositoryHint}
        error={repositoryError}
      >
        {(control) =>
          typedRepository ? (
            <Input
              {...control}
              value={repository}
              onChange={(event) => set(event.target.value, tag)}
              placeholder={
                registry.namespace
                  ? `${registry.namespace}/my-env`
                  : 'nebari-dev/my-env'
              }
              autoComplete="off"
              spellCheck={false}
            />
          ) : repositories.isPending ? (
            <LoadingSelect id={control.id} what="Loading repositories…" />
          ) : (
            <ListSelect
              id={control.id}
              placeholder={
                repositories.data?.repositories?.length
                  ? 'Choose a repository'
                  : 'This registry has no repositories'
              }
              options={(repositories.data?.repositories ?? []).map(
                (r) => r.name ?? '',
              )}
              value={repository}
              onChange={(value) => set(value, '')}
              aria-invalid={control['aria-invalid']}
              aria-describedby={control['aria-describedby']}
            />
          )
        }
      </FormField>
      <FormField
        label="Tag"
        error={
          error ??
          (tags.isError && !typedRepository ? errorText(tags.error) : undefined)
        }
      >
        {(control) =>
          typedTag ? (
            <Input
              {...control}
              value={tag}
              onChange={(event) => set(repository, event.target.value)}
              placeholder="a3f9c1b"
              autoComplete="off"
              spellCheck={false}
            />
          ) : repository && tags.isPending ? (
            <LoadingSelect id={control.id} what="Loading tags…" />
          ) : (
            <ListSelect
              id={control.id}
              placeholder={
                repository ? 'Choose a tag' : 'Choose a repository first'
              }
              disabled={!repository}
              options={(tags.data?.tags ?? []).map((t) => t.name ?? '')}
              value={tag}
              onChange={(value) => set(repository, value)}
              aria-invalid={control['aria-invalid']}
              aria-describedby={control['aria-describedby']}
            />
          )
        }
      </FormField>
    </>
  );
}

function LoadingSelect({ id, what }: { id: string; what: string }) {
  return (
    <Select disabled>
      <SelectTrigger id={id}>
        <span className="flex items-center gap-2 text-muted-foreground">
          <Spinner size="xs" aria-hidden="true" role="presentation" />
          {what}
        </span>
      </SelectTrigger>
    </Select>
  );
}

function ListSelect({
  id,
  options,
  value,
  placeholder,
  disabled,
  onChange,
  ...aria
}: {
  id: string;
  options: string[];
  value: string;
  placeholder: string;
  disabled?: boolean;
  onChange: (value: string) => void;
  'aria-invalid'?: boolean;
  'aria-describedby'?: string;
}) {
  return (
    <Select
      value={value || null}
      disabled={disabled || options.length === 0}
      onValueChange={(next) => onChange(String(next ?? ''))}
    >
      <SelectTrigger id={id} {...aria}>
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {options.map((option) => (
          <SelectItem key={option} value={option}>
            {option}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/** What the address holds: its name, description and platforms. */
function BundleCard({ bundle }: { bundle: BundleInfo }) {
  return (
    <div className="flex flex-col gap-1 rounded-md border border-border px-3 py-2.5">
      <span className="font-medium text-foreground text-sm">
        {bundle.name || 'Unnamed environment'}
      </span>
      {bundle.description ? (
        <span className="text-muted-foreground text-xs">
          {bundle.description}
        </span>
      ) : null}
      {bundle.platforms?.length ? (
        <span className="text-muted-foreground text-xs">
          {bundle.platforms.join(', ')}
        </span>
      ) : null}
    </div>
  );
}

/**
 * "Import from registry" and its dialog: the entry point of the projects
 * list's empty state (part 2's slot) and of the Registries page.
 */
export function ImportFromRegistryButton({
  variant = 'secondary',
}: {
  variant?: 'default' | 'secondary';
}) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger render={<Button variant={variant} />}>
        Import from registry
      </DialogTrigger>
      <ImportFromRegistryDialogContent onDone={() => setOpen(false)} />
    </Dialog>
  );
}
