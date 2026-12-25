// runTest runs the extension's tests in a real VS Code, which it downloads
// into .vscode-test, on a copy of test-fixtures/workspace, with goty and
// goty-lsp built from this checkout. With GOTY_VSCODE_GO=1 it installs
// vscode-go too and runs the debugging tests, which need Delve.
import * as cp from 'child_process';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { downloadAndUnzipVSCode, resolveCliArgsFromVSCodeExecutablePath, runTests } from '@vscode/test-electron';

function run(command: string, args: string[], cwd: string): void {
	const r = cp.spawnSync(command, args, { cwd, stdio: 'inherit', shell: process.platform === 'win32' });
	if (r.status !== 0) {
		throw new Error(`${command} ${args.join(' ')}: ${r.error ?? `exit status ${r.status}`}`);
	}
}

// download is run for a command that gets something from a server, which can fail for a while: it
// tries again.
async function download(command: string, args: string[], cwd: string): Promise<void> {
	for (let seconds = 10; ; seconds *= 2) {
		try {
			return run(command, args, cwd);
		} catch (err) {
			if (seconds > 40) {
				throw err;
			}
			console.error(`${err}\ntrying again in ${seconds} seconds`);
			await new Promise((resolve) => setTimeout(resolve, seconds * 1000));
		}
	}
}

async function main(): Promise<void> {
	const extensionRoot = path.resolve(__dirname, '..', '..');
	const repoRoot = path.resolve(extensionRoot, '..', '..');
	const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'goty-vscode-'));
	try {
		const bin = path.join(tmp, 'bin');
		run('go', ['build', '-o', bin + path.sep, './cmd/goty', './cmd/goty-lsp'], repoRoot);
		const workspace = path.join(tmp, 'workspace');
		fs.cpSync(path.join(extensionRoot, 'test-fixtures', 'workspace'), workspace, { recursive: true });

		const vscodeExecutablePath = await downloadAndUnzipVSCode(process.env.GOTY_VSCODE_VERSION || 'stable');
		const withGo = process.env.GOTY_VSCODE_GO === '1';
		if (withGo) {
			const [cli, ...args] = resolveCliArgsFromVSCodeExecutablePath(vscodeExecutablePath);
			await download(cli, [...args, '--install-extension', 'golang.go'], extensionRoot);
		}
		await runTests({
			vscodeExecutablePath,
			extensionDevelopmentPath: extensionRoot,
			extensionTestsPath: path.join(__dirname, 'suite', 'index'),
			launchArgs: [workspace],
			extensionTestsEnv: {
				PATH: bin + path.delimiter + (process.env.PATH ?? ''),
				GOTY_VSCODE_GO: withGo ? '1' : '',
			},
		});
	} finally {
		fs.rmSync(tmp, { recursive: true, force: true });
	}
}

// The tar that @vscode/test-electron runs sometimes does not end, which would
// keep node waiting for it.
main().then(() => process.exit(0), (err) => {
	console.error(err);
	process.exit(1);
});
