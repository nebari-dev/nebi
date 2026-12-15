import {
  ShareDialog,
  type ShareDialogProps,
  type SubjectSearchState,
} from '@nebi/ui/components/sharing/ShareDialog';
import type { Role } from '@nebi/ui/lib/roles';
import type { ShareEntry, ShareSubject } from '@nebi/ui/lib/sharing';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';

const user = (name: string, id = `u-${name}`): ShareSubject => ({
  kind: 'user',
  id,
  name,
});
const group = (name: string, id = `g-${name}`): ShareSubject => ({
  kind: 'group',
  id,
  name,
});

const ALEX = user('alex.kim');
const SAM = user('sam.garcia');
const JORDAN = user('jordan.lee');
const JOAQUIN = user('joaquin.ruiz');
const TEAM = group('team-jatic');
const JOBS = group('team-jobs');

/** The prototype's ml-baseline: alex.kim owns it, sam.garcia can edit. */
const PROTOTYPE_SHARES: ShareEntry[] = [
  { subject: ALEX, role: 'owner' },
  { subject: SAM, role: 'edit' },
  { subject: TEAM, role: 'view' },
];

const DIRECTORY = [ALEX, SAM, JORDAN, JOAQUIN, TEAM, JOBS];

type Write = () => Promise<unknown>;

interface HarnessOptions {
  shares?: ShareEntry[] | undefined;
  canManage?: boolean;
  viewerId?: string;
  search?: Partial<SubjectSearchState>;
  /** Replaces the write each callback does, e.g. to make it fail. */
  give?: (subject: ShareSubject, role: Role) => Promise<unknown>;
  change?: (subject: ShareSubject, role: Role) => Promise<unknown>;
  remove?: (subject: ShareSubject) => Promise<unknown>;
  props?: Partial<ShareDialogProps>;
}

/**
 * The dialog as an app drives it: the shares in state, writes applied to
 * them, and a search over a fixed directory for the typed text.
 */
function renderDialog(options: HarnessOptions = {}) {
  const calls: string[] = [];
  const onOpenChange = vi.fn();
  const onSearchChange = vi.fn();

  function Harness() {
    const [shares, setShares] = useState<ShareEntry[] | undefined>(
      'shares' in options ? options.shares : PROTOTYPE_SHARES,
    );
    const [query, setQuery] = useState('');
    const apply = (subject: ShareSubject, role: Role | null) =>
      setShares((current = []) => {
        const rest = current.filter(
          (s) =>
            !(s.subject.kind === subject.kind && s.subject.id === subject.id),
        );
        return role ? [...rest, { subject, role }] : rest;
      });
    const results = query.trim()
      ? DIRECTORY.filter((s) =>
          s.name.toLowerCase().includes(query.trim().toLowerCase()),
        )
      : [];
    const write = async (fn: Write | undefined, then: () => void) => {
      if (fn) await fn();
      then();
    };
    return (
      <ShareDialog
        open
        onOpenChange={onOpenChange}
        projectName="ml-baseline"
        shares={shares}
        canManage={options.canManage ?? true}
        viewerId={options.viewerId ?? SAM.id}
        onSearchChange={(text) => {
          onSearchChange(text);
          setQuery(text);
        }}
        search={{ results, loading: false, error: null, ...options.search }}
        onGive={(subject, role) => {
          calls.push(`give ${subject.name} ${role}`);
          return write(
            options.give &&
              (() => options.give?.(subject, role) as Promise<unknown>),
            () => apply(subject, role),
          );
        }}
        onChangeRole={(subject, role, previous) => {
          calls.push(`change ${subject.name} ${previous}->${role}`);
          return write(
            options.change &&
              (() => options.change?.(subject, role) as Promise<unknown>),
            () => apply(subject, role),
          );
        }}
        onRemove={(subject, previous) => {
          calls.push(`remove ${subject.name} ${previous}`);
          return write(
            options.remove &&
              (() => options.remove?.(subject) as Promise<unknown>),
            () => apply(subject, null),
          );
        }}
        {...options.props}
      />
    );
  }

  const view = render(<Harness />);
  return {
    view,
    calls,
    onOpenChange,
    onSearchChange,
    user: userEvent.setup(),
  };
}

const dialog = () => screen.getByRole('dialog', { name: 'Share ml-baseline' });
const accessList = () =>
  within(screen.getByRole('region', { name: 'Who has access' })).getByRole(
    'list',
  );
const rows = () => within(accessList()).getAllByRole('listitem');
const rowOf = (name: string) => {
  const found = rows().find((li) => li.textContent?.includes(name));
  if (!found) throw new Error(`no row for ${name}`);
  return found;
};
const field = () =>
  screen.getByRole('combobox', { name: 'Add people or groups' });

/** axe on the document, as jsdom can run it: colour contrast needs a renderer. */
async function expectAxeClean() {
  const results = await axe.run(document.body, {
    runOnly: {
      type: 'tag',
      values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'],
    },
    rules: { 'color-contrast': { enabled: false } },
  });
  expect(
    results.violations.map((v) => ({
      id: v.id,
      nodes: v.nodes.map((n) => n.target),
    })),
  ).toEqual([]);
}

describe('ShareDialog, for an owner or an admin', () => {
  it('shows the prototype’s dialog: title, field, role, Share and who has access', async () => {
    renderDialog();
    expect(dialog()).toHaveAccessibleDescription(
      'People and groups you add can open this project on the server.',
    );
    expect(field()).toHaveAttribute('placeholder', 'Search people or groups');
    expect(
      screen.getByRole('button', { name: 'Role for who you add: Can view' }),
    ).toHaveTextContent('Can view');
    expect(screen.getByRole('button', { name: 'Share' })).toBeDisabled();
    expect(
      screen.getByRole('heading', { level: 3, name: 'Who has access' }),
    ).toBeInTheDocument();
    expect(rows().map((r) => r.textContent)).toEqual([
      'AKalex.kim Owner',
      'SGsam.garcia (you) Can edit',
      'TJteam-jatic Group Can view',
    ]);
    // The last owner has no menu: a project keeps an owner.
    expect(within(rowOf('alex.kim')).queryByRole('button')).toBeNull();
    expect(
      within(rowOf('sam.garcia')).getByRole('button', {
        name: 'Access for sam.garcia: Can edit',
      }),
    ).toBeInTheDocument();
    expect(
      within(rowOf('team-jatic')).getByRole('button', {
        name: 'Access for team-jatic: Can view',
      }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Done' })).toBeInTheDocument();
    await expectAxeClean();
  });

  it('describes each role in the menu, and offers Owner to a group too', async () => {
    const { user } = renderDialog();
    await user.click(
      screen.getByRole('button', { name: 'Role for who you add: Can view' }),
    );
    let menu = await screen.findByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitemcheckbox')
        .map((item) => [item.textContent, item.getAttribute('aria-checked')]),
    ).toEqual([
      ['OwnerPush, manage access, delete the project', 'false'],
      ['Can editPush. Can’t delete the project', 'false'],
      ['Can viewImport and install. Can’t push', 'true'],
    ]);
    expect(within(menu).queryByRole('menuitem')).toBeNull();
    await expectAxeClean();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());

    await user.click(
      screen.getByRole('button', { name: 'Access for team-jatic: Can view' }),
    );
    menu = await screen.findByRole('menu');
    const owner = within(menu).getByRole('menuitemcheckbox', {
      name: /^Owner/,
    });
    // The prototype says "Not available for groups"; Owner goes to a group
    // (https://github.com/nebari-dev/nebi/issues/742, assumption 3).
    expect(owner).not.toHaveAttribute('aria-disabled', 'true');
    expect(owner).toHaveTextContent('Push, manage access, delete the project');
    expect(
      within(menu).getByRole('menuitem', { name: 'Remove access' }),
    ).toBeInTheDocument();
  });

  it('suggests people and groups for the typed text, picks one and shares', async () => {
    const { user, calls, onSearchChange } = renderDialog();
    await user.type(field(), 'jo');
    expect(onSearchChange).toHaveBeenLastCalledWith('jo');
    const options = await screen.findAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual([
      'JLjordan.lee',
      'JRjoaquin.ruiz',
      'TJteam-jobs Group',
    ]);
    await user.click(screen.getByRole('option', { name: /jordan\.lee/ }));
    expect(field()).toHaveValue('jordan.lee');
    const share = await screen.findByRole('button', { name: 'Share' });
    expect(share).toBeEnabled();
    await user.click(share);
    expect(calls).toEqual(['give jordan.lee view']);
    await waitFor(() =>
      expect(rowOf('jordan.lee')).toHaveTextContent('Can view'),
    );
    // The field is cleared for the next one, and keeps the focus.
    expect(field()).toHaveValue('');
    expect(field()).toHaveFocus();
    expect(screen.getByRole('button', { name: 'Share' })).toBeDisabled();
  });

  it('leaves out who already has access, and says when no one matches', async () => {
    const { user } = renderDialog();
    await user.type(field(), 'team');
    expect(
      (await screen.findAllByRole('option')).map((o) => o.textContent),
    ).toEqual(['TJteam-jobs Group']);
    await user.clear(field());
    await user.type(field(), 'zz');
    expect(
      await screen.findByText(
        'No one by that name has signed in to this server.',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole('option')).toBeNull();
  });

  it('says it is searching, and why a search failed', async () => {
    const first = renderDialog({ search: { loading: true, results: [] } });
    await first.user.type(field(), 'jo');
    expect(await screen.findByText('Searching…')).toBeInTheDocument();
    first.view.unmount();

    const second = renderDialog({
      search: { loading: false, error: 'The server could not be reached.' },
    });
    await second.user.type(field(), 'zz');
    expect(
      await screen.findByText('The server could not be reached.'),
    ).toBeInTheDocument();
  });

  it('gives the picked role with Enter, from the keyboard alone', async () => {
    const { user, calls } = renderDialog();
    // The field has the focus when the dialog opens.
    await waitFor(() => expect(field()).toHaveFocus());
    await user.keyboard('jordan');
    await screen.findByRole('option', { name: /jordan\.lee/ });
    await user.keyboard('{Enter}');
    expect(field()).toHaveValue('jordan.lee');
    // Tab to the role, open it, pick Can edit.
    await user.tab();
    expect(
      screen.getByRole('button', { name: 'Role for who you add: Can view' }),
    ).toHaveFocus();
    await user.keyboard('{Enter}');
    const menu = await screen.findByRole('menu');
    await waitFor(() =>
      expect(within(menu).getAllByRole('menuitemcheckbox')[0]).toHaveFocus(),
    );
    await user.keyboard('{ArrowDown}{Enter}');
    // As in the prototype, the menu stays open with the new role checked.
    await waitFor(() =>
      expect(
        within(menu).getByRole('menuitemcheckbox', { name: /^Can edit/ }),
      ).toHaveAttribute('aria-checked', 'true'),
    );
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    // Focus is back on the role button, which now says Can edit.
    const role = screen.getByRole('button', {
      name: 'Role for who you add: Can edit',
    });
    await waitFor(() => expect(role).toHaveFocus());
    await user.keyboard('{Shift>}{Tab}{/Shift}');
    expect(field()).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(calls).toEqual(['give jordan.lee edit']);
    await waitFor(() =>
      expect(rowOf('jordan.lee')).toHaveTextContent('Can edit'),
    );
  });

  it('gives Owner to a group', async () => {
    const { user, calls } = renderDialog();
    await user.type(field(), 'jobs');
    await user.click(await screen.findByRole('option', { name: /team-jobs/ }));
    await user.click(
      screen.getByRole('button', { name: 'Role for who you add: Can view' }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Owner/ }),
    );
    await user.keyboard('{Escape}');
    await user.click(await screen.findByRole('button', { name: 'Share' }));
    expect(calls).toEqual(['give team-jobs owner']);
    await waitFor(() =>
      expect(rowOf('team-jobs')).toHaveTextContent('team-jobs Group Owner'),
    );
    // Two owners now: each can be changed.
    expect(
      within(rowOf('alex.kim')).getByRole('button', {
        name: 'Access for alex.kim: Owner',
      }),
    ).toBeInTheDocument();
  });

  it('keeps the pick and says why when a give is refused', async () => {
    const { user } = renderDialog({
      give: () =>
        Promise.reject(new Error('jordan.lee is no longer on this server.')),
    });
    await user.type(field(), 'jordan');
    await user.click(
      await screen.findByRole('option', { name: /jordan\.lee/ }),
    );
    await user.click(await screen.findByRole('button', { name: 'Share' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'jordan.lee is no longer on this server.',
    );
    expect(field()).toHaveValue('jordan.lee');
    expect(field()).toHaveAttribute('aria-invalid', 'true');
    expect(field()).toHaveAccessibleDescription(
      'jordan.lee is no longer on this server.',
    );
  });

  it('shows Share busy while the give is on its way', async () => {
    let finish: () => void = () => {};
    const { user } = renderDialog({
      give: () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    });
    await user.type(field(), 'jordan');
    await user.click(
      await screen.findByRole('option', { name: /jordan\.lee/ }),
    );
    await user.click(await screen.findByRole('button', { name: 'Share' }));
    const busy = await screen.findByRole('button', { name: /Share/ });
    expect(busy).toHaveAttribute('aria-busy', 'true');
    expect(busy).toBeDisabled();
    await act(async () => finish());
    await waitFor(() => expect(rowOf('jordan.lee')).toBeInTheDocument());
  });

  it('changes a role from the row’s menu', async () => {
    const { user, calls } = renderDialog();
    await user.click(
      screen.getByRole('button', { name: 'Access for team-jatic: Can view' }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Can edit/ }),
    );
    expect(calls).toEqual(['change team-jatic view->edit']);
    await user.keyboard('{Escape}');
    expect(
      await screen.findByRole('button', {
        name: 'Access for team-jatic: Can edit',
      }),
    ).toBeInTheDocument();
  });

  it('does nothing when the role picked is the one the share has', async () => {
    const { user, calls } = renderDialog();
    await user.click(
      screen.getByRole('button', { name: 'Access for team-jatic: Can view' }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Can view/ }),
    );
    expect(calls).toEqual([]);
  });

  it('removes a share, and moves focus to the field once its row is gone', async () => {
    const { user, calls } = renderDialog();
    await user.click(
      screen.getByRole('button', { name: 'Access for team-jatic: Can view' }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    expect(calls).toEqual(['remove team-jatic view']);
    await waitFor(() =>
      expect(rows().map((r) => r.textContent)).toEqual([
        'AKalex.kim Owner',
        'SGsam.garcia (you) Can edit',
      ]),
    );
    await waitFor(() => expect(field()).toHaveFocus());
  });

  it('shows a row busy while its write is on its way, then the refusal on the row', async () => {
    let fail: (error: Error) => void = () => {};
    const { user } = renderDialog({
      change: () =>
        new Promise((_resolve, reject) => {
          fail = reject;
        }),
    });
    await user.click(
      screen.getByRole('button', { name: 'Access for team-jatic: Can view' }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Owner/ }),
    );
    await user.keyboard('{Escape}');
    const trigger = await screen.findByRole('button', {
      name: 'Access for team-jatic: Can view',
    });
    await waitFor(() => expect(trigger).toHaveAttribute('aria-busy', 'true'));
    expect(trigger).toBeDisabled();
    await act(async () =>
      fail(
        new Error(
          'A project needs at least one owner. Give Owner to someone else first.',
        ),
      ),
    );
    expect(within(rowOf('team-jatic')).getByRole('alert')).toHaveTextContent(
      'A project needs at least one owner. Give Owner to someone else first.',
    );
    expect(trigger).toBeEnabled();
    await expectAxeClean();
  });

  it('shows a generic sentence for a refusal without words', async () => {
    const { user } = renderDialog({ remove: () => Promise.reject('nope') });
    await user.click(
      screen.getByRole('button', { name: 'Access for sam.garcia: Can edit' }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    expect(
      await within(rowOf('sam.garcia')).findByRole('alert'),
    ).toHaveTextContent('Something went wrong. Try again.');
  });

  it('names a user or a group the server no longer has', () => {
    renderDialog({
      shares: [
        { subject: ALEX, role: 'owner' },
        { subject: user('', 'u-gone'), role: 'view' },
        { subject: group('', 'g-gone'), role: 'view' },
      ],
    });
    expect(rows().map((r) => r.textContent)).toEqual([
      'AKalex.kim Owner',
      '?Unknown user Can view',
      '?Unknown group Group Can view',
    ]);
  });

  it('closes with Done and with Escape, and starts afresh', async () => {
    const { user, onOpenChange } = renderDialog();
    await user.type(field(), 'jo');
    await screen.findAllByRole('option');
    // The first Escape closes the suggestions, the next the dialog.
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    onOpenChange.mockClear();
    await user.click(await screen.findByRole('button', { name: 'Done' }));
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
  });
});

describe('ShareDialog, for someone who cannot manage access', () => {
  it('shows who has access, read-only, with Remove access on their own row only', async () => {
    const { user, calls } = renderDialog({
      canManage: false,
      shares: [
        { subject: ALEX, role: 'owner' },
        { subject: SAM, role: 'view' },
        { subject: TEAM, role: 'edit' },
      ],
    });
    expect(dialog()).toHaveAccessibleDescription(
      'Only owners and server admins can change who has access.',
    );
    expect(
      screen.queryByRole('combobox', { name: 'Add people or groups' }),
    ).toBeNull();
    expect(screen.queryByRole('button', { name: 'Share' })).toBeNull();
    expect(within(rowOf('alex.kim')).queryByRole('button')).toBeNull();
    expect(within(rowOf('team-jatic')).queryByRole('button')).toBeNull();
    expect(rowOf('team-jatic')).toHaveTextContent('Can edit');
    await expectAxeClean();

    await user.click(
      within(rowOf('sam.garcia')).getByRole('button', {
        name: 'Access for sam.garcia: Can view',
      }),
    );
    const menu = await screen.findByRole('menu');
    expect(within(menu).queryByRole('menuitemcheckbox')).toBeNull();
    await user.click(
      within(menu).getByRole('menuitem', { name: 'Remove access' }),
    );
    expect(calls).toEqual(['remove sam.garcia view']);
    // No field to go back to: focus goes to Done.
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Done' })).toHaveFocus(),
    );
  });
});

describe('ShareDialog, loading and failing', () => {
  it('shows the list loading', async () => {
    renderDialog({ shares: undefined });
    expect(accessList()).toHaveAttribute('aria-busy', 'true');
    expect(screen.getByRole('status')).toHaveTextContent(
      'Loading who has access',
    );
    expect(within(accessList()).queryAllByRole('listitem')).toEqual([]);
    await expectAxeClean();
  });

  it('says the list could not be read, and tries again', async () => {
    const onRetry = vi.fn();
    const { user } = renderDialog({
      shares: undefined,
      props: {
        loadError: 'The server could not be reached.',
        onRetry,
      },
    });
    const region = screen.getByRole('region', { name: 'Who has access' });
    expect(region).toHaveTextContent('Couldn’t load who has access');
    expect(region).toHaveTextContent('The server could not be reached.');
    await user.click(within(region).getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledOnce();
    expect(screen.queryByRole('status')).toBeNull();
    await expectAxeClean();
  });
});
