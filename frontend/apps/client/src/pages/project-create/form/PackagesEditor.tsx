import { Button } from '@nebi/ui/components/ui/button';
import { Field, FieldLabel } from '@nebi/ui/components/ui/field';
import { Input } from '@nebi/ui/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@nebi/ui/components/ui/select';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import { toast } from '@nebi/ui/components/ui/toast';
import { Plus, Trash } from 'lucide-react';
import {
  type KeyboardEvent,
  type Ref,
  useEffect,
  useRef,
  useState,
} from 'react';
import {
  joinConstraint,
  missingVersionError,
  operatorLabel,
  PACKAGE_NAME,
  type PackageRow,
  packagesMissingVersion,
  splitConstraint,
  VERSION_OPERATORS,
} from '../manifest';

const NAME_WIDTH = 'w-[200px]';
const ACTIONS_WIDTH = 'w-[138px]';

function OperatorItems() {
  return VERSION_OPERATORS.map(([operator, meaning]) => (
    <SelectItem key={operator} value={operator}>
      <span
        className={operator === 'none' ? 'shrink-0' : 'w-6 shrink-0 font-mono'}
      >
        {operatorLabel(operator)}
      </span>
      <span className="text-muted-foreground">{meaning}</span>
    </SelectItem>
  ));
}

interface PackagesEditorProps {
  packages: PackageRow[];
  onChange: (packages: PackageRow[]) => void;
  /** The id of the section's heading, which names the table. */
  labelledBy: string;
  emptyText?: string;
  /**
   * Whether to say which packages have an operator and no version: the
   * form sets it once it was submitted, and does not send such a package.
   */
  showMissingVersions?: boolean;
  /** The version box of the first such package, for the form to focus. */
  missingVersionRef?: Ref<HTMLInputElement>;
}

/**
 * The packages of the form: a row to add one (name, operator, version),
 * and a table of the packages, each with its operator and version to edit
 * and a remove button. An operator can be chosen for a package before its
 * version is typed; until then the package is one of packagesMissingVersion.
 */
export function PackagesEditor({
  packages,
  onChange,
  labelledBy,
  emptyText = 'No packages yet. You can still create an empty project.',
  showMissingVersions = false,
  missingVersionRef,
}: PackagesEditorProps) {
  const [name, setName] = useState('');
  const [operator, setOperator] = useState('>=');
  const [version, setVersion] = useState('');
  const [error, setError] = useState<string | null>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const missing = packagesMissingVersion(packages);
  const missingError = showMissingVersions
    ? missingVersionError(missing)
    : null;
  const missingErrorId = `${labelledBy}-missing-version`;

  const add = () => {
    const n = name.trim().toLowerCase();
    if (!n) {
      setError('Enter a package name.');
      nameRef.current?.focus();
      return;
    }
    if (!PACKAGE_NAME.test(n)) {
      setError(
        'Package names use letters, numbers, hyphens, underscores or dots.',
      );
      nameRef.current?.focus();
      return;
    }
    // A blank version here is any version, whatever the operator shows:
    // it starts at ">=", which nobody chose.
    const constraint = version.trim() ? joinConstraint(operator, version) : '*';
    const exists = packages.some((p) => p.name === n);
    onChange(
      exists
        ? packages.map((p) => (p.name === n ? { name: n, constraint } : p))
        : [...packages, { name: n, constraint }],
    );
    if (exists) {
      toast.add({
        title: `Updated ${n}`,
        description: `Version constraint is now ${constraint}.`,
      });
    }
    setName('');
    setVersion('');
    setError(null);
    nameRef.current?.focus();
  };
  const onEnter = (event: KeyboardEvent) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      add();
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2">
        <div className="flex items-end gap-2">
          <Field invalid={!!error} className={`${NAME_WIDTH} shrink-0 gap-1`}>
            <FieldLabel className="text-foreground">Package name</FieldLabel>
            <Input
              ref={nameRef}
              value={name}
              onChange={(event) => {
                setName(event.target.value);
                setError(null);
              }}
              onKeyDown={onEnter}
              placeholder="Package name"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
          <Field className="min-w-0 flex-1 gap-1">
            <FieldLabel
              id={`${labelledBy}-version`}
              className="text-foreground"
            >
              Version
            </FieldLabel>
            <div className="flex gap-2">
              <Select
                value={operator}
                onValueChange={(value) => value && setOperator(value)}
              >
                <SelectTrigger
                  className="w-20 shrink-0"
                  aria-label="Version operator"
                >
                  <SelectValue>
                    {(value: string) => operatorLabel(value)}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent align="start" className="min-w-56">
                  <OperatorItems />
                </SelectContent>
              </Select>
              <Input
                value={version}
                onChange={(event) => setVersion(event.target.value)}
                onKeyDown={onEnter}
                placeholder="e.g. 1.0"
                aria-labelledby={`${labelledBy}-version`}
                autoComplete="off"
                spellCheck={false}
                className="min-w-0 flex-1"
              />
            </div>
          </Field>
          <Button
            type="button"
            variant="secondary"
            size="lg"
            className="h-8 w-[130px] shrink-0"
            onClick={add}
          >
            <Plus />
            Add package
          </Button>
        </div>
        {error && (
          <p className="text-destructive-foreground text-xs" role="alert">
            {error}
          </p>
        )}
      </div>
      <Table aria-labelledby={labelledBy}>
        <TableHeader>
          <TableRow>
            <TableHead className={NAME_WIDTH}>Name</TableHead>
            <TableHead>Version constraint</TableHead>
            <TableHead className={ACTIONS_WIDTH}>
              <span className="sr-only">Actions</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {packages.map((pkg) => (
            <PackageTableRow
              key={pkg.name}
              pkg={pkg}
              onChange={(constraint) =>
                onChange(
                  packages.map((p) =>
                    p.name === pkg.name ? { ...p, constraint } : p,
                  ),
                )
              }
              onRemove={() =>
                onChange(packages.filter((p) => p.name !== pkg.name))
              }
              describedBy={
                missingError && missing.includes(pkg.name)
                  ? missingErrorId
                  : undefined
              }
              versionRef={
                pkg.name === missing[0] ? missingVersionRef : undefined
              }
            />
          ))}
          {packages.length === 0 && (
            <TableRow>
              <TableCell
                colSpan={3}
                className="h-16 text-center text-muted-foreground"
              >
                {emptyText}
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
      {missingError && (
        <p
          id={missingErrorId}
          className="text-destructive-foreground text-xs"
          role="alert"
        >
          {missingError}
        </p>
      )}
    </div>
  );
}

function PackageTableRow({
  pkg,
  onChange,
  onRemove,
  describedBy,
  versionRef,
}: {
  pkg: PackageRow;
  onChange: (constraint: string) => void;
  onRemove: () => void;
  /** The id of the error that names this package, when it is shown. */
  describedBy?: string;
  versionRef?: Ref<HTMLInputElement>;
}) {
  const [operator, shown] = splitConstraint(pkg.constraint);
  const [version, setVersion] = useState(shown);
  // A constraint changed elsewhere (Add package again) shows here.
  useEffect(() => setVersion(shown), [shown]);
  const commit = () => {
    // Clearing a version allows any version, as the page says. An operator
    // chosen while there is no version stays, and waits for one.
    const next =
      version.trim() || !shown ? joinConstraint(operator, version) : '*';
    if (next !== pkg.constraint) onChange(next);
    setVersion(splitConstraint(next)[1]);
  };
  return (
    <TableRow>
      <TableCell className="h-10 py-2">{pkg.name}</TableCell>
      <TableCell className="h-10 py-1 pr-0 pl-2">
        <div className="flex items-center gap-2">
          <Select
            value={operator}
            onValueChange={(value) =>
              value && onChange(joinConstraint(value, version))
            }
          >
            <SelectTrigger
              className="w-20 shrink-0"
              aria-label={`Version operator for ${pkg.name}`}
            >
              <SelectValue>
                {(value: string) => operatorLabel(value)}
              </SelectValue>
            </SelectTrigger>
            <SelectContent align="start" className="min-w-56">
              <OperatorItems />
            </SelectContent>
          </Select>
          <Input
            ref={versionRef}
            value={version}
            onChange={(event) => setVersion(event.target.value)}
            onBlur={commit}
            onKeyDown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault();
                commit();
              }
            }}
            placeholder={operator === 'none' ? 'any' : 'version'}
            aria-label={`Version for ${pkg.name}`}
            aria-invalid={describedBy && !version.trim() ? true : undefined}
            aria-describedby={describedBy}
            autoComplete="off"
            spellCheck={false}
            className="min-w-0 flex-1"
          />
        </div>
      </TableCell>
      <TableCell className="h-10 py-1 text-center">
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={`Remove ${pkg.name}`}
          onClick={onRemove}
        >
          <Trash />
        </Button>
      </TableCell>
    </TableRow>
  );
}
