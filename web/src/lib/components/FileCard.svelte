<script lang="ts">
	import { formatBytes } from '$lib/format';

	let { name, size, type = '' }: { name: string; size: number; type?: string } = $props();
</script>

<div class="flex items-center gap-3 rounded-xl border border-slate-200 bg-slate-50 p-4">
	<svg
		class="h-9 w-9 shrink-0 text-indigo-500"
		viewBox="0 0 24 24"
		fill="none"
		stroke="currentColor"
		stroke-width="1.5"
		stroke-linecap="round"
		stroke-linejoin="round"
		aria-hidden="true"
	>
		<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
		<path d="M14 3v5h5" />
	</svg>
	<div class="min-w-0">
		<p class="truncate font-medium text-slate-800" title={name}>{name}</p>
		<p class="text-sm text-slate-500">
			{formatBytes(size)}{type ? ` · ${type}` : ''}
		</p>
	</div>
</div>
