// The server UI's screens on the Vite dev server, with the API mocked: the
// sign-in screen and the frame, checked with axe in both themes. The flows
// against a real nebi-server are in e2e-server/.
import AxeBuilder from '@axe-core/playwright';
import { expect, type Page, test } from '@playwright/test';
import {
  expectNoCriticalOrSeriousA11yViolations,
  expectResolvedTheme,
  fulfillJson,
} from './helpers';

// With a menu open: Base UI puts focus guards around the popup, aria-hidden
// spans that hand focus on to the menu or back to the page. axe reads them
// as hidden focusable elements; they are left out of this check.
const expectNoSeriousViolationsWithMenuOpen = async (page: Page) => {
  const results = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .exclude('[data-base-ui-focus-guard]')
    .analyze();
  expect(
    results.violations
      .filter((v) => v.impact === 'critical' || v.impact === 'serious')
      .map(({ id, nodes }) => ({ id, targets: nodes.map((n) => n.target) })),
  ).toEqual([]);
};

const mockServerApi = async (page: Page) => {
  await page.route('**/api/v1/auth/config', (route) =>
    fulfillJson(route, { type: 'dummy' }),
  );
  await page.route('**/api/v1/auth/me', (route) =>
    route.request().headers().authorization?.startsWith('Bearer ')
      ? fulfillJson(route, {
          id: '00000000-0000-4000-8000-000000000001',
          username: 'sam.garcia',
          email: '',
          avatar_url: '',
          admin: true,
        })
      : fulfillJson(
          route,
          { error: { code: 'unauthorized', message: 'no token', details: {} } },
          401,
        ),
  );
};

for (const theme of ['light', 'dark'] as const) {
  test(`server sign-in and frame pass a11y checks in ${theme} mode @a11y`, async ({
    page,
  }) => {
    await mockServerApi(page);
    await page.emulateMedia({ colorScheme: theme });

    await page.goto('/projects');
    await expect(page).toHaveURL(/\/login$/);
    await expect(
      page.getByRole('heading', { name: /^Sign in to / }),
    ).toBeVisible();
    await expectResolvedTheme(page, theme);
    await expectNoCriticalOrSeriousA11yViolations(page);

    await page.getByLabel('Username').fill('sam.garcia');
    await page.getByLabel('Groups').fill('admin');
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(
      page.getByRole('heading', { name: 'Server projects' }),
    ).toBeVisible();
    await expect(
      page.getByRole('button', { name: /signed in as sam\.garcia/ }),
    ).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);

    await page.getByRole('button', { name: /signed in as sam\.garcia/ }).click();
    await expect(page.getByRole('menuitem', { name: 'Sign out' })).toBeVisible();
    await expectNoSeriousViolationsWithMenuOpen(page);
    await page.keyboard.press('Escape');

    await page.getByRole('button', { name: 'Theme' }).click();
    await expect(page.getByRole('menuitemradio')).toHaveCount(3);
    await expectNoSeriousViolationsWithMenuOpen(page);
  });
}
