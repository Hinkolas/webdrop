<script lang="ts">
	import './layout.css';
	import { resolve } from '$app/paths';
	import favicon from '$lib/assets/favicon.svg';

	let { children } = $props();
</script>

<svelte:head>
	<title>webdrop</title>
	<link rel="icon" href={favicon} />
</svelte:head>

<div class="flex min-h-dvh flex-col bg-slate-100 text-slate-900 antialiased">
	<header class="px-6 py-5">
		<a href={resolve('/')} class="inline-flex items-center gap-2">
			<img src={favicon} alt="" class="h-7 w-7" />
			<span class="text-xl font-semibold tracking-tight">webdrop</span>
		</a>
	</header>
	<main class="flex flex-1 items-center justify-center px-4 pb-16">
		<div class="w-full max-w-md">
			{@render children()}
		</div>
	</main>
	<footer class="px-6 py-4 text-center text-xs text-slate-400">
		Files stream live from sender to receiver — nothing is stored on the server.
	</footer>
</div>
