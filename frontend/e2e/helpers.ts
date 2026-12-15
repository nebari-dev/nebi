// Helpers of the Playwright tests: answering a mocked route, the resolved
// theme, and the axe check every screen passes. The client app's tests run
// against a real nebi-web (e2e-client/) and import the axe check from here.
import AxeBuilder from '@axe-core/playwright';
import { expect, type Page, type Route } from '@playwright/test';

export const fulfillJson = async (
  route: Route,
  body: unknown,
  status = 200,
) => {
  await route.fulfill({
    status,
    contentType: 'application/json',
    body: JSON.stringify(body),
  });
};

export const expectResolvedTheme = async (
  page: Page,
  theme: 'light' | 'dark',
) => {
  if (theme === 'dark') {
    await expect(page.locator('html')).toHaveClass(/dark/);
    return;
  }

  await expect(page.locator('html')).not.toHaveClass(/dark/);
};

export const expectNoCriticalOrSeriousA11yViolations = async (page: Page) => {
  // Disable CSS transitions/animations so axe measures settled colors rather
  // than intermediate values mid-transition (e.g. right after a theme switch),
  // which otherwise produces flaky color-contrast violations. Zeroing the
  // duration is not enough: a transition already in flight keeps running with
  // its original duration, and WebKit can leave it stuck at an intermediate
  // color for seconds under CI load. Removing the transition property cancels
  // in-flight transitions and snaps computed colors to their final values.
  // The style tag carries the page's CSP nonce, when it has one, so a page
  // served with a strict style-src takes it too.
  const nonce = await page.evaluate(
    () =>
      document
        .querySelector('meta[name="csp-style-nonce"]')
        ?.getAttribute('content') ?? undefined,
  );
  await page.evaluate(
    ({ nonce }) => {
      const style = document.createElement('style');
      if (nonce) style.nonce = nonce;
      style.textContent = `*, *::before, *::after {
        transition: none !important;
        animation: none !important;
      }`;
      document.head.appendChild(style);
    },
    { nonce },
  );

  const results = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  const violations = results.violations
    .filter(
      (violation) =>
        violation.impact === 'critical' || violation.impact === 'serious',
    )
    .map(({ id, impact, description, nodes }) => ({
      id,
      impact,
      description,
      targets: nodes.map((node) => node.target).slice(0, 3),
    }));

  expect(violations).toEqual([]);
};
