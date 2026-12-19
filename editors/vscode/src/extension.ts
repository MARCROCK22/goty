import * as path from 'path';
import * as vscode from 'vscode';
import { LanguageClient, LanguageClientOptions, RevealOutputChannelOn, ServerOptions } from 'vscode-languageclient/node';
import { GoDebugConfigurationProvider, goShim } from './debug';
import { findTool } from './tools';

let client: LanguageClient | undefined;

export async function activate(context: vscode.ExtensionContext): Promise<void> {
	context.subscriptions.push(
		vscode.commands.registerCommand('goty.restartLanguageServer', async () => {
			// With a new client, for goty.lspPath, which can have changed.
			const old = client;
			client = undefined;
			await old?.dispose();
			await startClient();
		}),
		vscode.debug.registerDebugConfigurationProvider(
			'go',
			new GoDebugConfigurationProvider(async () => {
				const goty = findTool('goty', vscode.workspace.getConfiguration('goty').get<string>('path'));
				if (!goty) {
					void warnNotFound('Goty: goty not found, so Delve builds without the .gty files. Install it, or set goty.path.', 'goty.path');
					return undefined;
				}
				return goShim(path.join(context.globalStorageUri.fsPath, 'bin'), goty);
			}),
		),
	);
	await turnOffGoLanguageServer();
	await startClient();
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
// the formatter, so it also chooses goty-lsp if nothing is chosen. A check that
// has a value in the workspace keeps it.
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
	const checks = checksOnSave.filter((name) => {
		const v = go.inspect(name);
		return v && v.workspaceValue === undefined && v.workspaceFolderValue === undefined && go.get(name) !== 'off';
	});
	const formats = !editor.get<string | null>('defaultFormatter');
	if (!serves && !formats && checks.length === 0) {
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
	if (serves) {
		await go.update('useLanguageServer', false, vscode.ConfigurationTarget.Workspace);
		void vscode.window.showInformationMessage(
			"Goty: turned off the Go extension's language server (go.useLanguageServer) and its checks on save in this workspace; goty-lsp serves the .go and .gty files.",
		);
	}
}
