<script lang="ts">
	import { renderSVG } from 'uqr';

	let { url }: { url: string } = $props();

	let copied = $state(false);
	let copyTimer: ReturnType<typeof setTimeout>;

	const qr = $derived(renderSVG(url, { border: 1 }));

	async function copy() {
		try {
			await navigator.clipboard.writeText(url);
			copied = true;
			clearTimeout(copyTimer);
			copyTimer = setTimeout(() => (copied = false), 1500);
		} catch {
			// clipboard unavailable (permissions/insecure context); the input
			// below stays selectable as a fallback
		}
	}
</script>

<div class="flex flex-col items-center gap-4">
	<div class="w-36 overflow-hidden rounded-lg border border-slate-200 sm:w-40">
		<!-- eslint-disable-next-line svelte/no-at-html-tags -- SVG generated locally by uqr from our own URL -->
		{@html qr}
	</div>
	<div class="flex w-full gap-2">
		<input
			class="min-w-0 flex-1 rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-700"
			type="text"
			readonly
			value={url}
			onfocus={(e) => e.currentTarget.select()}
		/>
		<button
			class="shrink-0 rounded-lg px-4 py-2 text-sm font-medium transition-colors
			{copied ? 'bg-emerald-100 text-emerald-700' : 'bg-indigo-600 text-white hover:bg-indigo-500'}"
			onclick={copy}
		>
			{copied ? 'Copied!' : 'Copy link'}
		</button>
	</div>
</div>
