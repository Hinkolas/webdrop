import type { PageLoad } from './$types';

// The receiver page talks to the API from the browser only; disabling SSR
// keeps the node container fully decoupled from the Go service.
export const ssr = false;

export const load: PageLoad = ({ params }) => ({ id: params.id });
