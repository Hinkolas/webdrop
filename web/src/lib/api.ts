import { env } from '$env/dynamic/public';

// API base URL. Empty (the default) means same-origin: in production a
// reverse proxy routes /api/* to the Go service, in dev the vite proxy does.
// Set PUBLIC_API_URL for split-origin deployments (requires CORS on the
// server via WEBDROP_ALLOWED_ORIGINS).
const apiBase = () => `${env.PUBLIC_API_URL ?? ''}/api`;

export type SessionState =
	'waiting' | 'ready' | 'transferring' | 'completed' | 'failed' | 'expired' | 'cancelled';

export const TERMINAL_STATES: SessionState[] = ['completed', 'failed', 'expired', 'cancelled'];

export interface SessionSnapshot {
	sessionId: string;
	fileName: string;
	fileSize: number;
	mimeType: string;
	state: SessionState;
	senderConnected: boolean;
	receiverConnected: boolean;
	uploadStarted: boolean;
	downloadStarted: boolean;
	bytesDelivered: number;
	failReason?: string;
	expiresAt: string;
}

export interface CreatedSession {
	sessionId: string;
	senderToken: string;
	expiresAt: string;
}

export type Role = 'sender' | 'receiver';

export async function createSession(file: File): Promise<CreatedSession> {
	const res = await fetch(`${apiBase()}/sessions`, {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ fileName: file.name, fileSize: file.size, mimeType: file.type })
	});
	if (!res.ok) throw new Error(await errorMessage(res));
	return res.json();
}

/** Returns the session snapshot, or null if the session does not exist. */
export async function getSession(id: string): Promise<SessionSnapshot | null> {
	const res = await fetch(`${apiBase()}/sessions/${encodeURIComponent(id)}`);
	if (res.status === 404) return null;
	if (!res.ok) throw new Error(await errorMessage(res));
	return res.json();
}

export function eventsUrl(id: string, role: Role, token?: string): string {
	const query = new URLSearchParams({ role });
	if (token) query.set('token', token);
	return `${apiBase()}/sessions/${encodeURIComponent(id)}/events?${query}`;
}

export function uploadUrl(id: string, token: string): string {
	return `${apiBase()}/sessions/${encodeURIComponent(id)}/upload?token=${encodeURIComponent(token)}`;
}

export function downloadUrl(id: string): string {
	return `${apiBase()}/sessions/${encodeURIComponent(id)}/download`;
}

function cancelUrl(id: string, token: string): string {
	return `${apiBase()}/sessions/${encodeURIComponent(id)}/cancel?token=${encodeURIComponent(token)}`;
}

export function cancelSession(id: string, token: string): Promise<Response> {
	return fetch(cancelUrl(id, token), { method: 'POST' });
}

/** Best-effort cancel for pagehide; sendBeacon survives page teardown. */
export function cancelSessionBeacon(id: string, token: string): void {
	navigator.sendBeacon(cancelUrl(id, token));
}

async function errorMessage(res: Response): Promise<string> {
	try {
		const body = await res.json();
		if (typeof body?.error === 'string') return body.error;
	} catch {
		// not JSON; fall through
	}
	return `request failed with status ${res.status}`;
}

/** Human-readable text for the failure reason codes the server emits. */
export function reasonText(reason: string | undefined): string {
	switch (reason) {
		case 'sender-disconnected':
			return 'The sender disconnected.';
		case 'receiver-disconnected':
			return 'The receiver disconnected.';
		case 'size-mismatch':
			return 'The file changed during the transfer.';
		case 'stalled':
			return 'The transfer stalled and was aborted.';
		case 'peer-timeout':
			return 'The other side did not respond in time.';
		case 'cancelled':
			return 'The transfer was cancelled.';
		case 'server-shutdown':
			return 'The server shut down.';
		default:
			return 'The transfer failed.';
	}
}
