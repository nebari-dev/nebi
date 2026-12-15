// The packages of the new-version form (screens/c16-create-new-version):
// a row to add a package (name, operator, version, Add package) and the
// table of packages, each with its operator, version and Remove.
import { Button } from '@nebi/ui/components/ui/button';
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
import { Plus, Trash2 } from 'lucide-react';
import { type KeyboardEvent, useRef, useState } from 'react';
import {
  type FormPackage,
  isPackageName,
  joinSpec,
  OPERATORS,
  operatorLabel,
  splitSpec,
} from './toml';

function OperatorItems() {
  return OPERATORS.map(([op, meaning]) => (
    <SelectItem key={op} value={op}>
      <span className={op === 'none' ? 'shrink-0' : 'w-6 shrink-0 font-mono'}>
        {operatorLabel(op)}
      </span>
      <span className="text-muted-foreground">{meaning}</span>
    </SelectItem>
  ));
}

function OperatorSelect({
  value,
  onChange,
  label,
}: {
  value: string;
  onChange: (op: string) => void;
  label: string;
}) {
  return (
    <Select value={value} onValueChange={(v) => v && onChange(v as string)}>
      <SelectTrigger className="w-20 shrink-0" aria-label={label}>
        <SelectValue>{(v: string) => operatorLabel(v)}</SelectValue>
      </SelectTrigger>
      <SelectContent align="start" className="min-w-56">
        <OperatorItems />
      </SelectContent>
    </Select>
  );
}

interface PackagesEditorProps {
  packages: FormPackage[];
  onChange: (packages: FormPackage[]) => void;
  labelledBy: string;
}

export function PackagesEditor({
  packages,
  onChange,
  labelledBy,
}: PackagesEditorProps) {
  const [name, setName] = useState('');
  const [op, setOp] = useState('>=');
  const [version, setVersion] = useState('');
  const [error, setError] = useState<string | null>(null);
  const nameInput = useRef<HTMLInputElement>(null);
  const add = () => {
    const n = name.trim().toLowerCase();
    if (!n) {
      setError('Enter a package name.');
      nameInput.current?.focus();
      return;
    }
    if (!isPackageName(n)) {
      setError(
        'Package names use letters, numbers, hyphens, underscores or dots.',
      );
      nameInput.current?.focus();
      return;
    }
    const spec = joinSpec(op, version);
    const exists = packages.some((p) => p.name === n);
    onChange(
      exists
        ? packages.map((p) => (p.name === n ? { name: n, spec } : p))
        : [...packages, { name: n, spec }],
    );
    if (exists) {
      toast.add({
        title: `Updated ${n}`,
        description: `Version constraint is now ${spec}.`,
      });
    }
    setName('');
    setVersion('');
    setError(null);
    nameInput.current?.focus();
  };
  const onEnter = (e: KeyboardEvent) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      add();
    }
  };
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2">
        <div className="flex items-end gap-2">
          <div className="flex w-[200px] shrink-0 flex-col gap-1">
            <label
              htmlFor="new-package-name"
              className="font-medium text-foreground text-sm"
            >
              Package name
            </label>
            <Input
              id="new-package-name"
              ref={nameInput}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setError(null);
              }}
              onKeyDown={onEnter}
              placeholder="Package name"
              autoComplete="off"
              spellCheck={false}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? 'new-package-error' : undefined}
            />
          </div>
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <span
              id="new-package-version"
              className="font-medium text-foreground text-sm"
            >
              Version
            </span>
            <div className="flex gap-2">
              <OperatorSelect value={op} onChange={setOp} label="Version" />
              <Input
                value={version}
                onChange={(e) => setVersion(e.target.value)}
                onKeyDown={onEnter}
                placeholder="e.g. 1.0"
                aria-labelledby="new-package-version"
                autoComplete="off"
                spellCheck={false}
                className="min-w-0 flex-1"
              />
            </div>
          </div>
          <Button
            type="button"
            variant="secondary"
            size="lg"
            className="h-8 w-[130px] shrink-0"
            onClick={add}
          >
            <Plus aria-hidden="true" />
            Add package
          </Button>
        </div>
        {error ? (
          <p
            id="new-package-error"
            role="alert"
            className="text-destructive-foreground text-xs"
          >
            {error}
          </p>
        ) : null}
      </div>
      <Table aria-labelledby={labelledBy}>
        <TableHeader>
          <TableRow>
            <TableHead className="w-[200px]">Name</TableHead>
            <TableHead>Version constraint</TableHead>
            <TableHead className="w-[138px]">
              <span className="sr-only">Actions</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {packages.map((p) => (
            <PackageRow
              key={p.name}
              pkg={p}
              onChange={(spec) =>
                onChange(
                  packages.map((q) => (q.name === p.name ? { ...q, spec } : q)),
                )
              }
              onRemove={() =>
                onChange(packages.filter((q) => q.name !== p.name))
              }
            />
          ))}
          {packages.length === 0 ? (
            <TableRow>
              <TableCell
                colSpan={3}
                className="h-16 text-center text-muted-foreground"
              >
                No packages. The new version would be an empty environment.
              </TableCell>
            </TableRow>
          ) : null}
        </TableBody>
      </Table>
    </div>
  );
}

function PackageRow({
  pkg,
  onChange,
  onRemove,
}: {
  pkg: FormPackage;
  onChange: (spec: string) => void;
  onRemove: () => void;
}) {
  const [op, initial] = splitSpec(pkg.spec);
  const [version, setVersion] = useState(initial);
  const commit = () => {
    const spec = joinSpec(op, version);
    if (spec !== pkg.spec) onChange(spec);
    setVersion(splitSpec(spec)[1]);
  };
  return (
    <TableRow>
      <TableCell className="h-10 py-2">{pkg.name}</TableCell>
      <TableCell className="h-10 py-1 pr-0 pl-2">
        <div className="flex items-center gap-2">
          <OperatorSelect
            value={op}
            onChange={(next) => onChange(joinSpec(next, version))}
            label={`Version operator for ${pkg.name}`}
          />
          <Input
            value={version}
            onChange={(e) => setVersion(e.target.value)}
            onBlur={commit}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                commit();
              }
            }}
            placeholder="any"
            aria-label={`Version for ${pkg.name}`}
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
          <Trash2 aria-hidden="true" />
        </Button>
      </TableCell>
    </TableRow>
  );
}
