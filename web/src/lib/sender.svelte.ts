import {
	cancelSession,
	cancelSessionBeacon,
	createSession,
	getSession,
	reasonText,
	uploadUrl,
	TERMINAL_STATES,
	type SessionSnapshot
} from '$lib/api';
import { connectEvents } from '$lib/sse';
import { RateTracker } from '$lib/format';

export type SenderPhase = 'idle' | 'creating' | 'waiting' | 'ready' | 'sending' | 'done' | 'failed';

/**
 * Sender-side session state machine. All state derives from server snapshots
 * pushed over SSE, so reconnects and refresh races resolve themselves; local
 * phase changes are only optimistic fast paths.
 */
export class SenderSession {
	phase = $state<SenderPhase>('idle');
	file = $state<File | null>(null);
	link = $state('');
	error = $state('');
	receiverConnected = $state(false);
	receiverAccepted = $state(false);
	bytes = $state(0);
	rate = $state(0);
	eta = $state<number | null>(null);
	reconnecting = $state(false);

	private id = '';
	private token = '';
	private closeEvents: (() => void) | null = null;
	private tracker = new RateTracker();

	async create(file: File): Promise<void> {
		if (this.phase !== 'idle') return;
		this.file = file;
		this.phase = 'creating';
		try {
			const created = await createSession(file);
			this.id = created.sessionId;
			this.token = created.senderToken;
			this.link = `${location.origin}/s/${created.sessionId}`;
			this.phase = 'waiting';
			this.closeEvents = connectEvents(this.id, 'sender', this.token, {
				onSnapshot: (snap) => this.applySnapshot(snap),
				onProgress: (bytes) => this.applyProgress(bytes),
				onCompleted: () => (this.phase = 'done'),
				onFailed: (reason) => this.fail(reasonText(reason)),
				onExpired: () => this.fail('The link expired before the transfer started.'),
				onConnectionChange: (up) => (this.reconnecting = !up),
				onDead: () => this.resync()
			});
			window.addEventListener('pagehide', this.onPageHide);
		} catch (err) {
			this.fail(err instanceof Error ? err.message : 'Could not create the session.');
		}
	}

	/**
	 * Starts the upload. fetch streams the File from disk; the response only
	 * arrives when the whole transfer settled, and SSE events carry the
	 * authoritative outcome before that.
	 */
	async send(): Promise<void> {
		if (this.phase !== 'ready' || !this.file) return;
		this.phase = 'sending';
		try {
			const res = await fetch(uploadUrl(this.id, this.token), {
				method: 'POST',
				body: this.file
			});
			if (!res.ok && this.phase === 'sending') {
				const body = await res.json().catch(() => null);
				this.fail(body?.error ?? 'The upload was rejected.');
			}
		} catch {
			if (this.phase === 'sending') this.fail('The connection dropped during the upload.');
		}
	}

	async cancel(): Promise<void> {
		if (this.id) await cancelSession(this.id, this.token).catch(() => {});
	}

	destroy(): void {
		this.closeEvents?.();
		this.closeEvents = null;
		window.removeEventListener('pagehide', this.onPageHide);
	}

	private onPageHide = () => {
		// Best-effort teardown so the receiver isn't left waiting; sessions
		// are one-shot, so leaving the page means giving up.
		if (this.id && this.phase !== 'done' && this.phase !== 'failed') {
			cancelSessionBeacon(this.id, this.token);
		}
	};

	private applySnapshot(snap: SessionSnapshot): void {
		this.receiverConnected = snap.receiverConnected;
		this.receiverAccepted = snap.downloadStarted;
		if (snap.bytesDelivered > this.bytes) this.applyProgress(snap.bytesDelivered);
		switch (snap.state) {
			case 'waiting':
			case 'ready':
				// Never downgrade an optimistic 'sending'.
				if (this.phase === 'waiting' || this.phase === 'ready') {
					this.phase = snap.state === 'ready' ? 'ready' : 'waiting';
				}
				break;
			case 'transferring':
				this.phase = 'sending';
				break;
			case 'completed':
				this.phase = 'done';
				break;
			case 'expired':
				this.fail('The link expired before the transfer started.');
				break;
			case 'failed':
			case 'cancelled':
				this.fail(reasonText(snap.failReason));
				break;
		}
	}

	private applyProgress(bytes: number): void {
		this.bytes = bytes;
		this.tracker.update(bytes);
		this.rate = this.tracker.bytesPerSec;
		this.eta = this.file ? this.tracker.eta(this.file.size - bytes) : null;
	}

	/** The SSE stream died permanently; ask the server what really happened. */
	private async resync(): Promise<void> {
		try {
			const snap = await getSession(this.id);
			if (!snap) {
				this.fail('The session no longer exists.');
				return;
			}
			this.applySnapshot(snap);
			if (!TERMINAL_STATES.includes(snap.state)) {
				this.fail('Lost the connection to the server.');
			}
		} catch {
			this.fail('Lost the connection to the server.');
		}
	}

	private fail(message: string): void {
		if (this.phase === 'done') return;
		this.error = message;
		this.phase = 'failed';
		this.closeEvents?.();
		this.closeEvents = null;
	}
}
