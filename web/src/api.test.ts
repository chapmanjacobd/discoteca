import { afterEach, describe, expect, it, vi } from 'vitest';
import { fetchAPI, withCSRFHeaders } from './api';

afterEach(() => {
    document.cookie = 'disco_csrf=; Max-Age=0; Path=/';
    vi.restoreAllMocks();
});

describe('withCSRFHeaders', () => {
    it('leaves safe methods unchanged', () => {
        document.cookie = 'disco_csrf=abc123; Path=/';
        const options = { method: 'GET' };
        expect(withCSRFHeaders(options)).toBe(options);
    });

    it('adds the CSRF cookie value to mutating requests', () => {
        document.cookie = 'disco_csrf=abc123; Path=/';
        const options = withCSRFHeaders({ method: 'POST' });
        expect(new Headers(options.headers).get('X-CSRF-Token')).toBe('abc123');
    });

    it('preserves an explicit CSRF header and existing headers', () => {
        document.cookie = 'disco_csrf=abc123; Path=/';
        const options = withCSRFHeaders({
            method: 'DELETE',
            headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': 'explicit' },
        });
        const headers = new Headers(options.headers);
        expect(headers.get('X-CSRF-Token')).toBe('explicit');
        expect(headers.get('Content-Type')).toBe('application/json');
    });

    it('does not add a header when no cookie exists', () => {
        const options = withCSRFHeaders({ method: 'POST' });
        expect(new Headers(options.headers).has('X-CSRF-Token')).toBe(false);
    });
});

describe('fetchAPI', () => {
    it('sends the CSRF header with mutating requests', async () => {
        document.cookie = 'disco_csrf=token-value; Path=/';
        const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{}', { status: 200 }));
        await fetchAPI('/api/rate', { method: 'POST', body: '{}' });
        const [, init] = fetchMock.mock.calls[0];
        expect(new Headers(init?.headers).get('X-CSRF-Token')).toBe('token-value');
    });
});
