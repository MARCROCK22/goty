import * as path from 'path';
import * as vscode from 'vscode';
import { LanguageClient, LanguageClientOptions, Middleware, RevealOutputChannelOn, ServerOptions } from 'vscode-languageclient/node';
import { GoDebugConfigurationProvider, goShim } from './debug';
import { Tests } from './tests';
import { findTool, inPath } from './tools';

let client: LanguageClient | undefined;

const findGoty = (): string | undefined => findTool('goty', vscode.workspace.getConfiguration('goty').get<string>('path'));

export async function activate(context: vscode.ExtensionContext): Promise<{ tests: Tests }> {
	const tests = new Tests({
		command: async (command, arg) => client?.sendRequest('workspace/executeCommand', { command, arguments: [arg] }),
		goty: () => {
			const goty = findGoty();
			if (!goty) {
				void warnNotFound('Goty: goty, which runs the tests, not found. Install it, or set goty.path.', 'goty.path');
			}
			return goty;
		},
	});
	context.subscriptions.push(
		tests,
		vscode.commands.registerCommand('goty.restartLanguageServer', async () => {
			// With a new client, for goty.lspPath, which can have changed.
			const old = client;
			client = undefined;
			await old?.dispose();
			await startClient();
			void tests.refresh();
		}),
		vscode.debug.registerDebugConfigurationProvider(
			'go',
			new GoDebugConfigurationProvider(async () => {
				const goty = findGoty();
				if (!goty) {
					void warnNotFound('Goty: goty not found, so Delve builds without the .gty files. Install it, or set goty.path.', 'goty.path');
					return undefined;
				}
				return goShim(path.join(context.globalStorageUri.fsPath, 'bin'), goty);
			}),
		),
	);
	try {
		await turnOffGoLanguageServer();
	} catch (err) {
		// The file of the settings cannot be written, for example.
		void vscode.window.showWarningMessage(`Goty: could not change the settings of the workspace for the Go extension: ${String(err)}`);
	}
	await startClient();
	void tests.refresh();
	return { tests };
}

export async function deactivate(): Promise<void> {
	await client?.stop();
}

// warnNotFound says that one of goty's programs is not there, and offers how to
// install it and the setting with its path.
async function warnNotFound(message: string, setting: string): Promise<void> {
	const install = 'How to Install', settings = 'Open Settings';
	switch (await vscode.window.showErrorMessage(message, install, settings)) {
		case install:
			await vscode.env.openExternal(vscode.Uri.parse('https://github.com/MARCROCK22/goty/blob/main/docs/install.md'));
			break;
		case settings:
			await vscode.commands.executeCommand('workbench.action.openSettings', setting);
	}
}

// startClient runs goty-lsp for the .go and .gty files: one gopls serves both.
async function startClient(): Promise<void> {
	const lsp = findTool('goty-lsp', vscode.workspace.getConfiguration('goty').get<string>('lspPath'));
	if (!lsp) {
		await warnNotFound('Goty: goty-lsp not found. Install it, or set goty.lspPath.', 'goty.lspPath');
		return;
	}
	await waitForOtherGopls();
	const serverOptions: ServerOptions = { command: lsp };
	const clientOptions: LanguageClientOptions = {
		documentSelector: [
			{ scheme: 'file', language: 'goty' },
			{ scheme: 'file', language: 'go' },
			// Languages of vscode-go: gopls serves them too.
			{ scheme: 'file', language: 'go.mod' },
			{ scheme: 'file', language: 'go.work' },
		],
		// gopls reads its settings from the gopls section, as with vscode-go;
		// goty-lsp also reads some of them from here.
		initializationOptions: () => JSON.parse(JSON.stringify(vscode.workspace.getConfiguration('gopls'))),
		outputChannelName: 'Goty',
		// As vscode-go: a request that fails goes to the output, without a
		// notification. gopls refuses many while somebody is writing, such as
		// to format a file with syntax errors when it is saved, and the editor
		// shows those errors already.
		revealOutputChannelOn: RevealOutputChannelOn.Never,
		middleware: { handleWorkDoneProgress: quietly() },
	};
	client = new LanguageClient('goty', 'Goty', serverOptions, clientOptions);
	try {
		await client.start();
	} catch (err) {
		// The client has shown the error, such as "spawn UNKNOWN".
		client = undefined;
		void warnNotFound(`Goty: ${lsp} does not start (${errorText(err)}). ${blockedAdvice}`, 'goty.lspPath');
	}
}

// quietly returns a handler of the progress of the server that does not show
// the one of gopls.packages, which Tests asks for while somebody writes.
function quietly(): NonNullable<Middleware['handleWorkDoneProgress']> {
	const hidden = new Set<string | number>();
	return (token, params, next) => {
		if (params.kind === 'begin' && params.title === 'Packages') {
			hidden.add(token);
		}
		if (!hidden.has(token)) {
			next(token, params);
		} else if (params.kind === 'end') {
			hidden.delete(token);
		}
	};
}

// blockedAdvice is what can keep goty-lsp, which is there, from running.
const blockedAdvice = 'Run it in a terminal to see why. On Windows, the antivirus may have blocked it: see "How to Install".';

function errorText(err: unknown): string {
	return err instanceof Error ? err.message : String(err);
}

// waitForOtherGopls waits up to 10 seconds for another language client of
// gopls to go away: vscode-go's stops some time after its setting changes.
// While one runs, VS Code has gopls's commands (gopls.*), and a second client
// fails to register them, which breaks the quick fixes that run them.
async function waitForOtherGopls(): Promise<void> {
	const deadline = Date.now() + 10_000;
	for (;;) {
		const commands = await vscode.commands.getCommands(true);
		if (!commands.some((c) => c.startsWith('gopls.'))) {
			return;
		}
		if (Date.now() > deadline) {
			void vscode.window.showWarningMessage(
				"Goty: another gopls client (vscode-go's?) is running; its .go diagnostics will repeat goty-lsp's, without the .gty files.",
			);
			return;
		}
		await new Promise((resolve) => setTimeout(resolve, 200));
	}
}

// What vscode-go runs when a .go file is saved. Without its language server it
// builds and vets with the go command, which does not see .gty files, so it would
// mark as undefined what they declare; a linter does too.
const checksOnSave = ['buildOnSave', 'vetOnSave', 'lintOnSave'];

// turnOffGoLanguageServer turns off vscode-go's language server and its checks on
// save in this workspace when it has .gty files: goty-lsp serves its .go files
// too, and two gopls would report everything twice. vscode-go formats .go files
// itself then, and VS Code does not format them on save until one of the two is
// the formatter, so it also chooses goty-lsp if nothing is chosen. A setting that
// has a value in the workspace keeps it.
//
// vscode-go finds no tests without its language server, so its part of the
// Testing view is empty: Tests has them. Its commands, such as "Go: Test
// Package", and its tasks run goty in place of go.
async function turnOffGoLanguageServer(): Promise<void> {
	if (!vscode.workspace.getConfiguration('goty').get<boolean>('disableGoLanguageServer', true)) {
		return;
	}
	if (!vscode.extensions.getExtension('golang.go') || !vscode.workspace.workspaceFolders?.length) {
		return;
	}
	const go = vscode.workspace.getConfiguration('go');
	const editor = vscode.workspace.getConfiguration('editor', { languageId: 'go' });
	const serves = go.get<boolean>('useLanguageServer') !== false;
	const isFree = (name: string): boolean => {
		const v = go.inspect(name);
		return v !== undefined && v.workspaceValue === undefined && v.workspaceFolderValue === undefined;
	};
	const checks = checksOnSave.filter((name) => isFree(name) && go.get(name) !== 'off');
	const explores = isFree('testExplorer.enable') && go.get('testExplorer.enable') !== false;
	const tools = go.get<{ go?: string }>('alternateTools');
	// vscode-go and goty look for the other one only there.
	const runsGo = !tools?.go && inPath('goty') !== undefined && inPath('go') !== undefined;
	const formats = !editor.get<string | null>('defaultFormatter');
	if (!serves && !formats && !explores && !runsGo && checks.length === 0) {
		return;
	}
	const goty = await vscode.workspace.findFiles('**/*.{gty,goty}', '**/{node_modules,vendor,testdata}/**', 1);
	if (goty.length === 0) {
		return;
	}
	if (formats) {
		await editor.update('defaultFormatter', 'goty.goty', vscode.ConfigurationTarget.Workspace, true);
	}
	for (const name of checks) {
		await go.update(name, 'off', vscode.ConfigurationTarget.Workspace);
	}
	if (explores) {
		await go.update('testExplorer.enable', false, vscode.ConfigurationTarget.Workspace);
	}
	if (runsGo) {
		const own = go.inspect<object>('alternateTools')?.workspaceValue;
		await go.update('alternateTools', { ...own, go: 'goty' }, vscode.ConfigurationTarget.Workspace);
	}
	if (serves) {
		await go.update('useLanguageServer', false, vscode.ConfigurationTarget.Workspace);
	}
	const changes = [
		...(serves ? ["turned off the Go extension's language server (go.useLanguageServer) and its checks on save, as goty-lsp serves the .go and .gty files"] : []),
		...(explores ? ['turned off its tests (go.testExplorer.enable), as Goty has them'] : []),
		...(runsGo ? ['made its commands run goty (go.alternateTools)'] : []),
	];
	if (changes.length > 0) {
		void vscode.window.showInformationMessage(`Goty, in the settings of this workspace: ${changes.join('; ')}.`);
	}
}
