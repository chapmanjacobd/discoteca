import { appUrl } from './base';

const CSRF_COOKIE_NAME = 'disco_csrf';
const CSRF_HEADER_NAME = 'X-CSRF-Token';
const SAFE_METHODS = new Set(['GET', 'HEAD', 'OPTIONS', 'TRACE']);

function readCookie(name: string): string {
    if (typeof document === 'undefined' || !document.cookie) return '';
    for (const part of document.cookie.split(';')) {
        const trimmed = part.trim();
        if (!trimmed) continue;
        const separator = trimmed.indexOf('=');
        if (separator < 0) continue;
        const key = trimmed.slice(0, separator).trim();
        if (key !== name) continue;
        const value = trimmed.slice(separator + 1).trim();
        try {
            return decodeURIComponent(value);
        } catch {
            return value;
        }
    }
    return '';
}

export function withCSRFHeaders(options: RequestInit = {}): RequestInit {
    const method = (options.method ?? 'GET').toUpperCase();
    if (SAFE_METHODS.has(method)) return options;
    const token = readCookie(CSRF_COOKIE_NAME);
    if (!token) return options;
    const headers = new Headers(options.headers);
    if (!headers.has(CSRF_HEADER_NAME)) {
        headers.set(CSRF_HEADER_NAME, token);
    }
    return { ...options, headers };
}

export async function fetchAPI(url: string, options: RequestInit = {}): Promise<Response> {
    const resp = await fetch(appUrl(url), withCSRFHeaders(options));
    if (resp.status === 403) throw new Error('Access Denied');
    if (resp.status === 401) throw new Error('Unauthorized');
    return resp;
}
