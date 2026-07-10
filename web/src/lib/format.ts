const UNITS = ['B', 'kB', 'MB', 'GB', 'TB'];

export function formatBytes(n: number): string {
	if (!Number.isFinite(n) || n < 0) return '–';
	let value = n;
	let unit = 0;
	while (value >= 1000 && unit < UNITS.length - 1) {
		value /= 1000;
		unit++;
	}
	const digits = unit === 0 ? 0 : value >= 100 ? 0 : value >= 10 ? 1 : 2;
	return `${value.toFixed(digits)} ${UNITS[unit]}`;
}

export function formatRate(bytesPerSec: number): string {
	return `${formatBytes(bytesPerSec)}/s`;
}

export function formatEta(seconds: number): string {
	if (!Number.isFinite(seconds) || seconds < 0) return '–';
	const s = Math.round(seconds);
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m ${s % 60}s`;
	return `${Math.floor(m / 60)}h ${m % 60}m`;
}

/**
 * Smooths the transfer rate from progress events with an exponential moving
 * average, so the MB/s and ETA readouts don't jitter with every event.
 */
export class RateTracker {
	private lastBytes = 0;
	private lastTime = 0;
	private rate = 0;

	update(totalBytes: number, now: number = performance.now()): void {
		if (this.lastTime === 0) {
			this.lastBytes = totalBytes;
			this.lastTime = now;
			return;
		}
		const dt = (now - this.lastTime) / 1000;
		if (dt <= 0) return;
		const instant = (totalBytes - this.lastBytes) / dt;
		const alpha = 0.25;
		this.rate = this.rate === 0 ? instant : alpha * instant + (1 - alpha) * this.rate;
		this.lastBytes = totalBytes;
		this.lastTime = now;
	}

	get bytesPerSec(): number {
		return this.rate;
	}

	/** Estimated seconds remaining, or null while the rate is unknown. */
	eta(remainingBytes: number): number | null {
		if (this.rate <= 0) return null;
		return remainingBytes / this.rate;
	}

	reset(): void {
		this.lastBytes = 0;
		this.lastTime = 0;
		this.rate = 0;
	}
}
