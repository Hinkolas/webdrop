<script lang="ts">
	import FileCard from '$lib/components/FileCard.svelte';
	import TransferProgress from '$lib/components/TransferProgress.svelte';
	import { ReceiverSession } from '$lib/receiver.svelte';

	let { data }: { data: { id: string } } = $props();

	// Derived so navigating to a different drop link builds a fresh session.
	const receiver = $derived(new ReceiverSession(data.id));

	$effect(() => {
		const current = receiver;
		current.init();
		return () => current.destroy();
	});
</script>

<svelte:head><title>webdrop — receive a file</title></svelte:head>

{#if receiver.phase === 'loading'}
	<div class="rounded-2xl bg-white p-8 text-center text-slate-500 shadow-sm ring-1 ring-slate-200">
		Looking up this drop…
	</div>
{:else if receiver.phase === 'notfound'}
	<div class="space-y-3 rounded-2xl bg-white p-8 text-center shadow-sm ring-1 ring-slate-200">
		<p class="font-medium text-slate-800">This link doesn't exist</p>
		<p class="text-sm text-slate-500">
			It may have expired, or the transfer already happened. Ask the sender for a fresh link.
		</p>
	</div>
{:else if receiver.phase === 'busy'}
	<div class="space-y-3 rounded-2xl bg-white p-8 text-center shadow-sm ring-1 ring-slate-200">
		<p class="font-medium text-slate-800">This link is already open</p>
		<p class="text-sm text-slate-500">
			Someone else — or another one of your tabs — is already connected as the receiver.
		</p>
	</div>
{:else}
	<div class="space-y-4 rounded-2xl bg-white p-6 shadow-sm ring-1 ring-slate-200">
		<FileCard name={receiver.fileName} size={receiver.fileSize} type={receiver.mimeType} />

		{#if receiver.phase === 'waiting'}
			<p class="flex items-center justify-center gap-2 py-2 text-sm text-slate-500">
				<span class="h-2 w-2 animate-pulse rounded-full bg-slate-400"></span>
				{receiver.senderConnected
					? 'Connected. Waiting for the sender to start…'
					: 'The sender is currently offline…'}
			</p>
		{:else if receiver.phase === 'incoming'}
			<p class="text-center text-sm text-slate-500">Incoming file — ready when you are.</p>
			<button
				class="w-full rounded-xl bg-indigo-600 py-3 font-medium text-white transition-colors hover:bg-indigo-500"
				onclick={() => receiver.accept()}
			>
				Accept &amp; download
			</button>
		{:else if receiver.phase === 'receiving'}
			{#if receiver.bytes > 0}
				<TransferProgress
					bytes={receiver.bytes}
					total={receiver.fileSize}
					rate={receiver.rate}
					eta={receiver.eta}
				/>
			{:else}
				<p class="flex items-center justify-center gap-2 py-2 text-sm text-slate-500">
					<span class="h-2 w-2 animate-pulse rounded-full bg-indigo-500"></span>
					Starting the download…
				</p>
			{/if}
		{:else if receiver.phase === 'done'}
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
				<p class="font-medium text-slate-800">Download complete</p>
				<p class="text-sm text-slate-500">Check your downloads folder.</p>
			</div>
		{:else if receiver.phase === 'failed'}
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
				<p class="text-sm text-slate-500">{receiver.error}</p>
			</div>
		{/if}

		{#if receiver.reconnecting && (receiver.phase === 'waiting' || receiver.phase === 'incoming' || receiver.phase === 'receiving')}
			<p class="text-center text-xs text-amber-600">Connection lost — reconnecting…</p>
		{/if}
	</div>
{/if}
