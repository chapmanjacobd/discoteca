import { describe, it, expect, beforeEach, afterEach } from 'vitest';
import { setupTestEnvironment } from './test-helper';

describe('Document format viewer routing', () => {
    beforeEach(async () => {
        await setupTestEnvironment();
    });

    afterEach(() => {
        window.disco.closeActivePlayer();
    });

    it.each([
        'notes.txt',
        'notes.md',
        'notes.markdown',
        'chapter.html',
        'chapter.htm',
        'chapter.xhtml',
        'comic.cbz',
        'book.epub',
        'book.docx'
    ])('opens %s through the HTML document path', async (filename) => {
        await window.disco.openInDocumentViewer({ path: filename, media_type: 'text' });

        const iframe = document.querySelector('#document-container iframe');
        expect(iframe).not.toBeNull();
        expect(iframe.getAttribute('src')).toContain('/api/epub/');
    });

    it('opens PDF files directly', async () => {
        await window.disco.openInDocumentViewer({ path: 'book.pdf', media_type: 'text' });

        const iframe = document.querySelector('#document-container iframe');
        expect(iframe).not.toBeNull();
        expect(iframe.getAttribute('src')).toContain('/api/raw?path=');
    });
});
