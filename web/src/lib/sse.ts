import { eventsUrl, type Role, type SessionSnapshot } from '$lib/api';

export interface EventHandlers {
	/** Full state snapshot; sent on every (re)connect and on every change. */
	onSnapshot?: (snap: SessionSnapshot) => void;
	onProgress?: (bytes: number, total: number) => void;
	onCompleted?: () => void;
	onFailed?: (reason: string) => void;
	onExpired?: () => void;
	onPeerJoined?: (role: Role) => void;
	onPeerLeft?: (role: Role) => void;
	/** Transient connection state: false while EventSource is reconnecting. */
	onConnectionChange?: (connected: boolean) => void;
	/**
	 * The stream is permanently gone (HTTP 204/4xx: terminal session, slot
	 * conflict, bad token). EventSource hides the status code, so callers
	 * re-fetch the session to find out which; sawSnapshot disambiguates a
	 * stream that never got established at all.
	 */
	onDead?: (sawSnapshot: boolean) => void;
}

/**
 * Connects the SSE event stream for one session role. Returns a close
 * function. Terminal events close the stream — EventSource would otherwise
 * happily reconnect forever.
 */
export function connectEvents(
	id: string,
	role: Role,
	token: string | undefined,
	handlers: EventHandlers
): () => void {
	const es = new EventSource(eventsUrl(id, role, token));
	let sawSnapshot = false;
	let closed = false;

	const close = () => {
		closed = true;
		es.close();
	};

	const data = <T>(ev: MessageEvent): T => JSON.parse(ev.data) as T;

	es.addEventListener('open', () => handlers.onConnectionChange?.(true));
	es.addEventListener('state', (ev) => {
		sawSnapshot = true;
		handlers.onSnapshot?.(data<SessionSnapshot>(ev));
	});
	es.addEventListener('progress', (ev) => {
		const p = data<{ bytes: number; total: number }>(ev);
		handlers.onProgress?.(p.bytes, p.total);
	});
	es.addEventListener('peer-joined', (ev) => {
		handlers.onPeerJoined?.(data<{ role: Role }>(ev).role);
	});
	es.addEventListener('peer-left', (ev) => {
		handlers.onPeerLeft?.(data<{ role: Role }>(ev).role);
	});
	es.addEventListener('completed', () => {
		close();
		handlers.onCompleted?.();
	});
	es.addEventListener('failed', (ev) => {
		const reason = data<{ reason: string }>(ev).reason;
		close();
		handlers.onFailed?.(reason);
	});
	es.addEventListener('expired', () => {
		close();
		handlers.onExpired?.();
	});
	es.addEventListener('error', () => {
		if (closed) return;
		if (es.readyState === EventSource.CLOSED) {
			// Permanent: the server refused the stream (204/4xx).
			closed = true;
			handlers.onDead?.(sawSnapshot);
		} else {
			// Transient: EventSource is auto-reconnecting; the snapshot sent
			// on reconnect resyncs any missed state.
			handlers.onConnectionChange?.(false);
		}
	});

	return close;
}
