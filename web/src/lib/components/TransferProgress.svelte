<script lang="ts">
	import { formatBytes, formatEta, formatRate } from '$lib/format';

	let {
		bytes,
		total,
		rate,
		eta
	}: { bytes: number; total: number; rate: number; eta: number | null } = $props();

	const percent = $derived(total > 0 ? Math.min(100, (bytes / total) * 100) : 0);
</script>

<div class="space-y-2">
	<div
		class="h-3 w-full overflow-hidden rounded-full bg-slate-200"
		role="progressbar"
		aria-valuenow={Math.round(percent)}
		aria-valuemin={0}
		aria-valuemax={100}
	>
		<div
			class="h-full rounded-full bg-indigo-500 transition-[width] duration-300 ease-out"
			style="width: {percent}%"
		></div>
	</div>
	<div class="flex justify-between text-sm text-slate-500 tabular-nums">
		<span>{formatBytes(bytes)} of {formatBytes(total)} ({percent.toFixed(0)}%)</span>
		<span>
			{#if rate > 0}
				{formatRate(rate)}{eta !== null ? ` · ${formatEta(eta)} left` : ''}
			{/if}
		</span>
	</div>
</div>
