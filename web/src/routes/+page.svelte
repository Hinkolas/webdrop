<script lang="ts">
	import DropZone from '$lib/components/DropZone.svelte';
	import FileCard from '$lib/components/FileCard.svelte';
	import ShareLink from '$lib/components/ShareLink.svelte';
	import TransferProgress from '$lib/components/TransferProgress.svelte';
	import { SenderSession } from '$lib/sender.svelte';

	let sender = $state(new SenderSession());

	// Reassigning `sender` disposes the previous session's SSE stream.
	$effect(() => {
		const current = sender;
		return () => current.destroy();
	});

	function reset() {
		sender = new SenderSession();
	}

	async function cancel() {
		await sender.cancel();
		reset();
	}
</script>

<svelte:head><title>webdrop — share a file</title></svelte:head>

{#if sender.phase === 'idle' || sender.phase === 'creating'}
	<div class="space-y-6">
		<div class="text-center">
			<h1 class="text-2xl font-semibold tracking-tight">Share a file, live</h1>
			<p class="mt-2 text-sm text-slate-500">
				Pick a file to get a link. The transfer streams directly to the receiver while both of you
				are here.
			</p>
		</div>
		{#if sender.phase === 'idle'}
			<DropZone onfile={(file) => sender.create(file)} />
		{:else}
			<div
				class="rounded-2xl bg-white p-8 text-center text-slate-500 shadow-sm ring-1 ring-slate-200"
			>
				Creating your session…
			</div>
		{/if}
	</div>
{:else}
	<div class="space-y-4 rounded-2xl bg-white p-6 shadow-sm ring-1 ring-slate-200">
		{#if sender.file}
			<FileCard name={sender.file.name} size={sender.file.size} type={sender.file.type} />
		{/if}

		{#if sender.phase === 'waiting' || sender.phase === 'ready'}
			<ShareLink url={sender.link} />

			{#if sender.phase === 'ready'}
				<p class="flex items-center justify-center gap-2 text-sm text-emerald-600">
					<span class="h-2 w-2 rounded-full bg-emerald-500"></span>
					Receiver is connected
				</p>
				<button
					class="w-full rounded-xl bg-indigo-600 py-3 font-medium text-white transition-colors hover:bg-indigo-500"
					onclick={() => sender.send()}
				>
					Send file
				</button>
			{:else}
				<p class="flex items-center justify-center gap-2 text-sm text-slate-500">
					<span class="h-2 w-2 animate-pulse rounded-full bg-slate-400"></span>
					Waiting for someone to open the link…
				</p>
			{/if}
			<button
				class="w-full rounded-xl py-2 text-sm text-slate-400 transition-colors hover:text-slate-600"
				onclick={cancel}
			>
				Cancel
			</button>
		{:else if sender.phase === 'sending'}
			{#if sender.receiverAccepted || sender.bytes > 0}
				<TransferProgress
					bytes={sender.bytes}
					total={sender.file?.size ?? 0}
					rate={sender.rate}
					eta={sender.eta}
				/>
			{:else}
				<p class="flex items-center justify-center gap-2 py-2 text-sm text-slate-500">
					<span class="h-2 w-2 animate-pulse rounded-full bg-indigo-500"></span>
					Waiting for the receiver to accept…
				</p>
			{/if}
		{:else if sender.phase === 'done'}
			<div class="space-y-3 py-2 text-center">
				<div class="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-emerald-100">
					<svg
						class="h-6 w-6 text-emerald-600"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						stroke-width="2.5"
						stroke-linecap="round"
						stroke-linejoin="round"
						aria-hidden="true"
					>
						<path d="m5 13 4 4L19 7" />
					</svg>
				</div>
				<p class="font-medium text-slate-800">Delivered!</p>
				<p class="text-sm text-slate-500">The receiver got every byte.</p>
			</div>
			<button
				class="w-full rounded-xl bg-indigo-600 py-3 font-medium text-white transition-colors hover:bg-indigo-500"
				onclick={reset}
			>
				Share another file
			</button>
		{:else if sender.phase === 'failed'}
			<div class="space-y-3 py-2 text-center">
				<div class="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-red-100">
					<svg
						class="h-6 w-6 text-red-600"
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						stroke-width="2.5"
						stroke-linecap="round"
						stroke-linejoin="round"
						aria-hidden="true"
					>
						<path d="M6 6l12 12M18 6L6 18" />
					</svg>
				</div>
				<p class="font-medium text-slate-800">Transfer failed</p>
				<p class="text-sm text-slate-500">{sender.error}</p>
			</div>
			<button
				class="w-full rounded-xl bg-indigo-600 py-3 font-medium text-white transition-colors hover:bg-indigo-500"
				onclick={reset}
			>
				Start over
			</button>
		{/if}

		{#if sender.reconnecting && (sender.phase === 'waiting' || sender.phase === 'ready' || sender.phase === 'sending')}
			<p class="text-center text-xs text-amber-600">Connection lost — reconnecting…</p>
		{/if}
	</div>
{/if}
