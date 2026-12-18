import * as vscode from 'vscode';

// file returns the URI of a file of the test workspace, by its relative path.
export function file(rel: string): vscode.Uri {
	const folder = vscode.workspace.workspaceFolders?.[0];
	if (!folder) {
		throw new Error('no workspace folder');
	}
	return vscode.Uri.joinPath(folder.uri, ...rel.split('/'));
}

// waitFor calls f until it returns something other than undefined, and
// returns that; it fails after timeoutMs. The first time, goty-lsp may be
// installing gopls.
export async function waitFor<T>(what: string, f: () => T | undefined | Promise<T | undefined>, timeoutMs = 4 * 60 * 1000): Promise<T> {
	const start = Date.now();
	const deadline = start + timeoutMs;
	for (;;) {
		const v = await f();
		if (v !== undefined) {
			const waited = Date.now() - start;
			if (waited > 1000) {
				console.log(`      waited ${(waited / 1000).toFixed(1)}s for ${what}`);
			}
			return v;
		}
		if (Date.now() > deadline) {
			throw new Error(`timed out waiting for ${what}`);
		}
		await new Promise((resolve) => setTimeout(resolve, 250));
	}
}
