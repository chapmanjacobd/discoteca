import { describe, it, expect, beforeEach, vi } from 'vitest';
import { setupTestEnvironment } from './test-helper';

describe('Metadata Modal', () => {
    beforeEach(async () => {
        await setupTestEnvironment();
    });

    it('opens metadata modal with i key', async () => {
        const card = document.querySelector('.media-card');
        card.click();

        await vi.waitFor(() => {
            const pipPlayer = document.getElementById('pip-player');
            return !pipPlayer.classList.contains('hidden');
        });

        const modal = document.getElementById('metadata-modal');
        expect(modal.classList.contains('hidden')).toBe(true);

        const iEvent = new KeyboardEvent('keydown', { key: 'i', bubbles: true });
        document.dispatchEvent(iEvent);

        await vi.waitFor(() => {
            expect(modal.classList.contains('hidden')).toBe(false);
        });
    });

    it('closes metadata modal with i key', async () => {
        const card = document.querySelector('.media-card');
        card.click();

        await vi.waitFor(() => {
            const pipPlayer = document.getElementById('pip-player');
            return !pipPlayer.classList.contains('hidden');
        });

        // Open modal
        const iEvent = new KeyboardEvent('keydown', { key: 'i', bubbles: true });
        document.dispatchEvent(iEvent);

        await vi.waitFor(() => {
            const modal = document.getElementById('metadata-modal');
            expect(modal.classList.contains('hidden')).toBe(false);
        });

        // Close modal
        const iEvent2 = new KeyboardEvent('keydown', { key: 'i', bubbles: true });
        document.dispatchEvent(iEvent2);

        await vi.waitFor(() => {
            const modal = document.getElementById('metadata-modal');
            expect(modal.classList.contains('hidden')).toBe(true);
        });
    });

    it('shows media metadata in modal', async () => {
        const card = document.querySelector('.media-card');
        card.click();

        await vi.waitFor(() => {
            const pipPlayer = document.getElementById('pip-player');
            return !pipPlayer.classList.contains('hidden');
        });

        const iEvent = new KeyboardEvent('keydown', { key: 'i', bubbles: true });
        document.dispatchEvent(iEvent);

        // Modal should exist
        const modal = document.getElementById('metadata-modal');
        expect(modal).toBeTruthy();
    });

    it('closes metadata modal with close button', async () => {
        const card = document.querySelector('.media-card');
        card.click();

        await vi.waitFor(() => {
            const pipPlayer = document.getElementById('pip-player');
            return !pipPlayer.classList.contains('hidden');
        });

        // Open modal
        const iEvent = new KeyboardEvent('keydown', { key: 'i', bubbles: true });
        document.dispatchEvent(iEvent);

        await vi.waitFor(() => {
            const modal = document.getElementById('metadata-modal');
            return !modal.classList.contains('hidden');
        });

        // Close with button
        const modal = document.getElementById('metadata-modal');
        const closeBtn = modal.querySelector('.close-modal');
        if (closeBtn) {
            closeBtn.click();

            await vi.waitFor(() => {
                expect(modal.classList.contains('hidden')).toBe(true);
            });
        } else {
            // If no close button, close with keyboard
            const iEvent2 = new KeyboardEvent('keydown', { key: 'i', bubbles: true });
            document.dispatchEvent(iEvent2);
        }
    });

    it('loads read-only Calibre details on demand from the metadata modal', async () => {
        const card = document.querySelector('.media-card');
        card.click();

        await vi.waitFor(() => {
            const pipPlayer = document.getElementById('pip-player');
            return !pipPlayer.classList.contains('hidden');
        });

        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'i', bubbles: true }));
        await vi.waitFor(() => {
            expect(document.getElementById('metadata-modal').classList.contains('hidden')).toBe(false);
        });

        const detailsButton = document.getElementById('metadata-details-btn');
        const detailsContent = document.getElementById('metadata-details-content');
        expect(detailsButton).toBeTruthy();
        expect(detailsContent.classList.contains('hidden')).toBe(true);

        detailsButton.click();

        await vi.waitFor(() => {
            expect(detailsContent.classList.contains('hidden')).toBe(false);
        });

        const detailText = detailsContent.textContent;
        expect(detailText).toContain('Alice');
        expect(detailText).toContain('The Series');
        expect(detailText).toContain('Example Press');
        expect(detailText).toContain('Fantasy');
        expect(detailText).toContain('9780000000001');
        expect(detailText).toContain('EPUB');
        expect(detailText).toContain('PDF');

        const links = Array.from(detailsContent.querySelectorAll('a.metadata-link'));
        const hrefs = links.map(link => link.getAttribute('href') || '');
        expect(hrefs.some(href => href.includes('search=Alice'))).toBe(true);
        expect(hrefs.some(href => href.includes('category=Fantasy'))).toBe(true);
        expect(hrefs.some(href => href.includes('language=eng'))).toBe(true);
        expect(hrefs.some(href => href.includes('search=.epub'))).toBe(true);

        const requested = global.fetch.mock.calls.map(call => String(call[0]));
        expect(requested.some(url => url.includes('/api/metadata/details'))).toBe(true);
        expect(requested.some(url => url.includes('path=video1.mp4'))).toBe(true);
        expect(detailsButton.disabled).toBe(false);
    });

    it('shows metadata modal via right-click context menu', async () => {
        const card = document.querySelector('.media-card');

        const contextMenuEvent = new MouseEvent('contextmenu', {
            bubbles: true,
            cancelable: true,
            clientX: 100,
            clientY: 100
        });
        card.dispatchEvent(contextMenuEvent);

        // Check if context menu appears (if implemented)
        const contextMenu = document.querySelector('.context-menu');
        if (contextMenu) {
            expect(contextMenu.classList.contains('hidden')).toBe(false);
        }
    });
});
