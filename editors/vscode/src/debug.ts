import * as fs from 'fs';
import * as path from 'path';
import * as vscode from 'vscode';

// Debugging goes through vscode-go's debugger: Delve builds the program with
// the go command on its PATH. The extension puts a directory first on that
// PATH whose go is goty (a link to it, or a copy on Windows), so the build
// includes the .goty files; goty skips itself when it looks for the real go.
// The binary's line table names the .goty files (goty translates each one with
// a //line directive), so breakpoints and steps land in them.

// goShim makes dir/go (go.exe on Windows) run goty, and returns dir.
export async function goShim(dir: string, goty: string): Promise<string> {
	await fs.promises.mkdir(dir, { recursive: true });
	const go = path.join(dir, process.platform === 'win32' ? 'go.exe' : 'go');
	// Build it aside and rename it into place, which replaces the old one in
	// one step: another VS Code window may be doing the same.
	const tmp = `${go}.${process.pid}.tmp`;
	await fs.promises.rm(tmp, { force: true });
	if (process.platform === 'win32') {
		await fs.promises.copyFile(goty, tmp);
	} else {
		await fs.promises.symlink(path.resolve(goty), tmp);
	}
	try {
		await fs.promises.rename(tmp, go);
	} catch (err) {
		await fs.promises.rm(tmp, { force: true });
		// On Windows a running go.exe cannot be replaced: keep it.
		if (!fs.existsSync(go)) {
			throw err;
		}
	}
	return dir;
}

// withGoShim returns env with dir first on its PATH (or on the extension
// host's PATH, which Delve gets too, when env has none).
export function withGoShim(env: { [key: string]: string | null | undefined } | undefined, dir: string): { [key: string]: string | null | undefined } {
	const out = { ...(env ?? {}) };
	// Windows names it Path, and its variables ignore case.
	const key = Object.keys(out).find((k) => (process.platform === 'win32' ? k.toUpperCase() === 'PATH' : k === 'PATH')) ?? 'PATH';
	const base = out[key] ?? process.env.PATH ?? '';
	out[key] = base ? `${dir}${path.delimiter}${base}` : dir;
	return out;
}

// GoDebugConfigurationProvider adds goty to the go launch configurations of
// vscode-go. Attach configurations build nothing and stay as they are.
export class GoDebugConfigurationProvider implements vscode.DebugConfigurationProvider {
	constructor(private readonly shim: () => Promise<string | undefined>) {}

	async resolveDebugConfigurationWithSubstitutedVariables(
		_folder: vscode.WorkspaceFolder | undefined,
		config: vscode.DebugConfiguration,
	): Promise<vscode.DebugConfiguration | undefined> {
		if (config.request !== 'launch') {
			return config;
		}
		const dir = await this.shim();
		if (!dir) {
			return config;
		}
		return { ...config, env: withGoShim(config.env, dir) };
	}
}
