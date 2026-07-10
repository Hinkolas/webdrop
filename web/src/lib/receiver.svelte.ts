import {
	downloadUrl,
	getSession,
	reasonText,
	TERMINAL_STATES,
	type SessionSnapshot
} from '$lib/api';
import { connectEvents } from '$lib/sse';
import { RateTracker } from '$lib/format';

export type ReceiverPhase =
	| 'loading'
	| 'notfound'
	| 'busy' // the link is already open in another tab/browser
	| 'waiting' // connected; the sender has not started the transfer yet
	| 'incoming' // the sender started; waiting for the receiver to accept
	| 'receiving'
	| 'done'
	| 'failed';

/** Receiver-side session state machine; see SenderSession for the approach. */
export class ReceiverSession {
	phase = $state<ReceiverPhase>('loading');
	fileName = $state('');
	fileSize = $state(0);
	mimeType = $state('');
	error = $state('');
	senderConnected = $state(false);
	bytes = $state(0);
	rate = $state(0);
	eta = $state<number | null>(null);
	reconnecting = $state(false);
	accepted = $state(false);

	private closeEvents: (() => void) | null = null;
	private iframe: HTMLIFrameElement | null = null;
	private tracker = new RateTracker();

	constructor(private id: string) {}

	async init(): Promise<void> {
		let snap: SessionSnapshot | null;
		try {
			snap = await getSession(this.id);
		} catch {
			this.fail('Could not reach the server.');
			return;
		}
		if (!snap) {
			this.phase = 'notfound';
			return;
		}
		this.applyMeta(snap);
		if (TERMINAL_STATES.includes(snap.state)) {
			this.applySnapshot(snap);
			return;
		}
		this.closeEvents = connectEvents(this.id, 'receiver', undefined, {
			onSnapshot: (s) => this.applySnapshot(s),
			onProgress: (bytes) => this.applyProgress(bytes),
			onCompleted: () => (this.phase = 'done'),
			onFailed: (reason) => this.fail(reasonText(reason)),
			onExpired: () => this.fail('This link has expired.'),
			onConnectionChange: (up) => (this.reconnecting = !up),
			onDead: (sawSnapshot) => this.resolveDeadStream(sawSnapshot)
		});
	}

	/**
	 * Starts the actual download in a hidden iframe: an attachment response
	 * triggers the browser's native download, while an error response renders
	 * invisibly inside the iframe instead of navigating this page away.
	 */
	accept(): void {
		if (this.accepted || (this.phase !== 'incoming' && this.phase !== 'waiting')) return;
		this.accepted = true;
		this.phase = 'receiving';
		const iframe = document.createElement('iframe');
		iframe.hidden = true;
		iframe.src = downloadUrl(this.id);
		document.body.appendChild(iframe);
		this.iframe = iframe;
	}

	destroy(): void {
		this.closeEvents?.();
		this.closeEvents = null;
		this.iframe?.remove();
		this.iframe = null;
	}

	private applyMeta(snap: SessionSnapshot): void {
		this.fileName = snap.fileName;
		this.fileSize = snap.fileSize;
		this.mimeType = snap.mimeType;
	}

	private applySnapshot(snap: SessionSnapshot): void {
		this.applyMeta(snap);
		this.senderConnected = snap.senderConnected;
		if (snap.bytesDelivered > this.bytes) this.applyProgress(snap.bytesDelivered);
		switch (snap.state) {
			case 'waiting':
			case 'ready':
				this.phase = this.accepted ? 'receiving' : 'waiting';
				break;
			case 'transferring':
				this.phase = this.accepted ? 'receiving' : 'incoming';
				break;
			case 'completed':
				this.phase = 'done';
				break;
			case 'expired':
				this.fail('This link has expired.');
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
		this.eta = this.tracker.eta(this.fileSize - bytes);
	}

	/**
	 * The SSE stream was refused (EventSource hides the status code): either
	 * the session just ended (204), or another receiver holds the slot (409).
	 */
	private async resolveDeadStream(sawSnapshot: boolean): Promise<void> {
		try {
			const snap = await getSession(this.id);
			if (!snap) {
				this.phase = 'notfound';
				return;
			}
			if (TERMINAL_STATES.includes(snap.state)) {
				this.applySnapshot(snap);
				return;
			}
			if (!sawSnapshot) {
				this.phase = 'busy';
				return;
			}
			this.fail('Lost the connection to the server.');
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
