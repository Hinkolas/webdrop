<script lang="ts">
	let { onfile }: { onfile: (file: File) => void } = $props();

	let dragging = $state(false);

	function handleFiles(files: FileList | null | undefined) {
		const file = files?.[0];
		if (file) onfile(file);
	}
</script>

<label
	class="flex min-h-56 cursor-pointer flex-col items-center justify-center gap-3 rounded-2xl border-2 border-dashed p-8 text-center transition-colors
	{dragging
		? 'border-indigo-500 bg-indigo-50'
		: 'border-slate-300 bg-white hover:border-indigo-400 hover:bg-slate-50'}"
	ondragover={(e) => {
		e.preventDefault();
		dragging = true;
	}}
	ondragleave={() => (dragging = false)}
	ondrop={(e) => {
		e.preventDefault();
		dragging = false;
		handleFiles(e.dataTransfer?.files);
	}}
>
	<input
		type="file"
		class="sr-only"
		onchange={(e) => {
			handleFiles(e.currentTarget.files);
			e.currentTarget.value = '';
		}}
	/>
	<svg
		class="h-12 w-12 {dragging ? 'text-indigo-500' : 'text-slate-400'}"
		viewBox="0 0 24 24"
		fill="none"
		stroke="currentColor"
		stroke-width="1.5"
		stroke-linecap="round"
		stroke-linejoin="round"
		aria-hidden="true"
	>
		<path d="M12 3v12m0 0-4-4m4 4 4-4" />
		<path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
	</svg>
	<span class="text-lg font-medium text-slate-700">
		{dragging ? 'Drop it!' : 'Drop a file here'}
	</span>
	<span class="text-sm text-slate-500">or click to choose one</span>
</label>
