import * as assert from 'assert';
import * as vscode from 'vscode';
import { file, waitFor } from './util';

suite('goty', () => {
	suiteSetup(async () => {
		const ext = vscode.extensions.getExtension('goty.goty');
		assert.ok(ext, 'the goty extension is not installed');
		await ext.activate();
	});

	test('.goty files are in the goty language', async () => {
		const doc = await vscode.workspace.openTextDocument(file('lib.goty'));
		assert.strictEqual(doc.languageId, 'goty');
	});

	test('a .goty file nobody opened gets its errors', async () => {
		const diags = await waitFor('diagnostics on bad/bad.goty', () => {
			const d = vscode.languages.getDiagnostics(file('bad/bad.goty'));
			return d.length > 0 ? d : undefined;
		});
		assert.strictEqual(diags.length, 1, JSON.stringify(diags));
		assert.match(diags[0].message, /cannot use "s"/);
		assert.strictEqual(diags[0].range.start.line, 2);
	});

	test('a .go file sees what a .goty file declares', async () => {
		const use = await vscode.workspace.openTextDocument(file('use.go'));
		await vscode.window.showTextDocument(use);
		const atGreet = new vscode.Position(2, 28); // in Greet("x")

		const hovers = await waitFor('a hover on Greet', async () => {
			const h = await vscode.commands.executeCommand<vscode.Hover[]>('vscode.executeHoverProvider', use.uri, atGreet);
			return h.length > 0 ? h : undefined;
		});
		const text = hovers
			.flatMap((h) => h.contents)
			.map((c) => (typeof c === 'string' ? c : c.value))
			.join('\n');
		assert.match(text, /Greet returns a greeting/);

		const defs = await vscode.commands.executeCommand<(vscode.Location | vscode.LocationLink)[]>(
			'vscode.executeDefinitionProvider',
			use.uri,
			atGreet,
		);
		const targets = defs.map((d) => ('targetUri' in d ? d.targetUri : d.uri).fsPath);
		assert.deepStrictEqual(targets, [file('lib.goty').fsPath]);

		// Without the .goty files, Greet would be undefined; a second gopls
		// (vscode-go's) would say so.
		let errors: string[] = [];
		await waitFor('use.go without errors', () => {
			errors = vscode.languages
				.getDiagnostics(use.uri)
				.filter((d) => d.severity === vscode.DiagnosticSeverity.Error)
				.map((d) => `${d.source}: ${d.message}`);
			return errors.length === 0 ? true : undefined;
		}).catch((err) => assert.fail(`${err}; errors: ${errors.join('; ')}`));
	});

	test('.goty files are formatted as goty fmt does', async () => {
		const doc = await vscode.workspace.openTextDocument(file('unformatted.goty'));
		const edits = await waitFor('the edits that format unformatted.goty', async () => {
			const e = await vscode.commands.executeCommand<vscode.TextEdit[]>('vscode.executeFormatDocumentProvider', doc.uri, {
				insertSpaces: false,
				tabSize: 4,
			});
			return e && e.length > 0 ? e : undefined;
		});
		const edit = new vscode.WorkspaceEdit();
		edit.set(doc.uri, edits);
		await vscode.workspace.applyEdit(edit);
		assert.strictEqual(doc.getText(), 'package m\n\nfunc unformatted() int { return 1 }\n');
		assert.strictEqual(
			vscode.workspace.getConfiguration('editor', { uri: doc.uri, languageId: 'goty' }).get('formatOnSave'),
			true,
		);
		// Leave the fixture as it was.
		await vscode.window.showTextDocument(doc);
		await vscode.commands.executeCommand('workbench.action.revertAndCloseActiveEditor');
	});

	test("gopls's commands run through goty-lsp", async () => {
		const result = await vscode.commands.executeCommand<{ Packages: string[] }>('gopls.list_known_packages', {
			URI: file('use.go').toString(),
		});
		assert.ok(result.Packages.includes('fmt'), JSON.stringify(result));
	});

	test("vscode-go's language server is off in the workspace", function () {
		if (!vscode.extensions.getExtension('golang.go')) {
			this.skip();
		}
		const v = vscode.workspace.getConfiguration('go').inspect<boolean>('useLanguageServer');
		assert.strictEqual(v?.workspaceValue, false);
	});
});
