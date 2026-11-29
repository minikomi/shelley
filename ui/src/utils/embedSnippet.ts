// The Edit with Shelley snippet, as in embed/edit-with-shelley.html, which
// embedSnippet.test.ts checks it against. Its frame shows SNIPPET_SHELLEY.
export const SNIPPET = `<script defer src="https://shelley.example.com/edit-site/widget.js"></script>
`;
export const SNIPPET_SHELLEY = "https://shelley.example.com/";

// embedSnippet returns the snippet for the Shelley at location, and the
// VM's own host, as vm.exe.xyz, when that Shelley is the one exe.dev's
// proxy serves at shelleyHost, as vm.shelley.exe.xyz: the proxy decides
// who frames it, and lets only the VM's own pages. Any other Shelley
// decides that itself.
export function embedSnippet(
  location: { origin: string; hostname: string },
  shelleyHost?: string,
): { snippet: string; vmHost: string } {
  const vmHost =
    shelleyHost && location.hostname === shelleyHost ? shelleyHost.replace(".shelley.", ".") : "";
  const snippet = SNIPPET.replace(SNIPPET_SHELLEY, () => `${location.origin}/`);
  return { snippet, vmHost };
}
