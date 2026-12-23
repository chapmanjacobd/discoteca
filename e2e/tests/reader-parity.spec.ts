import { test, expect } from '../fixtures';

/**
 * Reader parity coverage for native TXT/HTML/CBZ plus existing EPUB/PDF paths.
 */
test.describe('Reader Parity', () => {
  test.use({ readOnly: true });

  test('opens a TXT document without calibre conversion', async ({ mediaPage, viewerPage, server }) => {
    await mediaPage.goto(server.getBaseUrl());
    await mediaPage.search('.txt');

    const card = mediaPage.mediaCards.filter({ hasText: /test-note/i }).first();
    await expect(card).toBeVisible();
    await card.click();

    await viewerPage.waitForDocumentModal();
    const iframeSrc = await viewerPage.getDocumentIframe().getAttribute('src');
    expect(iframeSrc).toContain('/api/epub/');

    const frame = mediaPage.page.frameLocator('#document-container iframe');
    await expect(frame.locator('body')).toContainText('Reader parity notes', { timeout: 10000 });
    await expect(frame.locator('body')).toContainText('Paragraph 160');

    await viewerPage.closeDocumentModal();
  });

  test('opens a CBZ comic and navigates pages', async ({ mediaPage, viewerPage, server }) => {
    await mediaPage.goto(server.getBaseUrl());
    await mediaPage.search('.cbz');

    const card = mediaPage.mediaCards.filter({ hasText: /test-comic/i }).first();
    await expect(card).toBeVisible();
    await card.click();

    await viewerPage.waitForDocumentModal();
    const frame = mediaPage.page.frameLocator('#document-container iframe');
    await expect(frame.locator('.toc-header')).toBeVisible({ timeout: 10000 });

    const select = frame.locator('.toc-nav select');
    await expect(select).toBeVisible();
    const options = await select.locator('option').all();
    expect(options.length).toBeGreaterThanOrEqual(3);

    const contentFrame = frame.frameLocator('#content-frame');
    await expect(contentFrame.locator('img')).toHaveAttribute('src', /page-0001\.png/);

    await select.selectOption({ index: 2 });
    await expect(contentFrame.locator('img')).toHaveAttribute('src', /page-0002\.jpg/, { timeout: 10000 });

    await viewerPage.closeDocumentModal();
  });

  test('restores saved document scroll progress', async ({ mediaPage, viewerPage, server }) => {
    await mediaPage.goto(server.getBaseUrl());
    await mediaPage.search('.txt');

    const card = mediaPage.mediaCards.filter({ hasText: /test-note/i }).first();
    await expect(card).toBeVisible();
    const path = await card.getAttribute('data-path');
    if (!path) throw new Error('missing data-path');
    expect(path).toBeTruthy();

    await mediaPage.page.evaluate((documentPath) => {
      const key = 'disco-document-progress';
      const stored = JSON.parse(localStorage.getItem(key) || '{}');
      stored[documentPath] = { scrollPercent: 0.5, chapter: '', last: Date.now() };
      localStorage.setItem(key, JSON.stringify(stored));
    }, path);

    await card.click();
    await viewerPage.waitForDocumentModal();

    const frame = mediaPage.page.frameLocator('#document-container iframe');
    await expect.poll(async () => {
      return await frame.locator('body').evaluate((body) => {
        const win = body.ownerDocument.defaultView;
        return win ? win.scrollY : 0;
      });
    }, { timeout: 10000 }).toBeGreaterThan(0);

    await viewerPage.closeDocumentModal();
  });

  test('reports malformed EPUB failures cleanly', async ({ mediaPage, viewerPage, server }) => {
    await mediaPage.goto(server.getBaseUrl());
    await mediaPage.search('.epub');

    const card = mediaPage.mediaCards.filter({ hasText: /broken/i }).first();
    await expect(card).toBeVisible();
    await card.click();
    await viewerPage.waitForDocumentModal();

    const iframeSrc = await viewerPage.getDocumentIframe().getAttribute('src');
    expect(iframeSrc).toContain('/api/epub/');

    const response = await mediaPage.page.request.get(new URL(iframeSrc!, mediaPage.page.url()).toString());
    expect([422, 501]).toContain(response.status());
    expect(await response.text()).toMatch(/Unable to open document|requires calibre/);

    const frame = mediaPage.page.frameLocator('#document-container iframe');
    await expect(frame.locator('body')).toContainText(/Unable to open document|requires calibre/, { timeout: 10000 });

    await viewerPage.closeDocumentModal();
  });

  test('reports unsupported document formats with 415', async ({ mediaPage, server }) => {
    await mediaPage.goto(server.getBaseUrl());
    await mediaPage.search('.zip');

    const card = mediaPage.mediaCards.filter({ hasText: /unsupported/i }).first();
    await expect(card).toBeVisible();
    const path = await card.getAttribute('data-path');
    if (!path) throw new Error('missing data-path');

    const encodedPath = path
      .replace(/^\/+/, '')
      .split('/')
      .map(encodeURIComponent)
      .join('/');
    const response = await mediaPage.page.request.get(
      new URL(`/api/epub/${encodedPath}`, server.getBaseUrl()).toString()
    );
    expect(response.status()).toBe(415);
    expect(await response.text()).toMatch(/Unsupported document format/);
  });
});
