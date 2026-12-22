import * as assert from 'assert';
import * as vscode from 'vscode';

// typed returns what is in a new file after somebody types keys in it, where the "|" is. The one
// of the result is where the cursor is.
async function typed(text: string, keys: string): Promise<string> {
	const doc = await vscode.workspace.openTextDocument({ language: 'goty', content: text.replace('|', '') });
	const editor = await vscode.window.showTextDocument(doc);
	const at = doc.positionAt(text.indexOf('|'));
	editor.selection = new vscode.Selection(at, at);
	for (const key of keys) {
		await vscode.commands.executeCommand('type', { text: key });
	}
	const end = doc.offsetAt(editor.selection.active);
	const out = doc.getText();
	return out.slice(0, end) + '|' + out.slice(end);
}

suite('strings of several lines', () => {
	teardown(() => vscode.commands.executeCommand('workbench.action.revertAndCloseActiveEditor'));

	for (const [name, text, keys, want] of [
		['a string', 'func f() {\n\tx := |\n}', '"a', 'func f() {\n\tx := "a|"\n}'],
		['an empty string', 'func f() {\n\tx := |\n}', '""', 'func f() {\n\tx := ""|\n}'],
		['three quotes', 'func f() {\n\tx := |\n}', '"""', 'func f() {\n\tx := """|\n}'],
		['its first line', 'func f() {\n\tx := |\n}', '"""\na', 'func f() {\n\tx := """\n\t\ta|\n}'],
		['to its end', 'func f() {\n\tx := |\n}', '"""\na\n"""\ny', 'func f() {\n\tx := """\n\t\ta\n\t\t"""\n\ty|\n}'],
		['to its end, after the text', 'func f() {\n\tx := |\n}', '"""\na\nb"""\ny', 'func f() {\n\tx := """\n\t\ta\n\t\tb"""\n\ty|\n}'],
		['an argument', 'func f() {\n\tg(\n\t\t|\n\t)\n}', '"""\na\n""",\nb', 'func f() {\n\tg(\n\t\t"""\n\t\t\ta\n\t\t\t""",\n\t\tb|\n\t)\n}'],
		['in a call', 'func f() {\n\tg(|)\n}', '"""\na\n"""', 'func f() {\n\tg("""\n\t\ta\n\t\t"""|)\n}'],
		['with values', 'func f() {\n\treturn |\n}', '$"""\n{x}\n"""', 'func f() {\n\treturn $"""\n\t\t{x}\n\t\t"""|\n}'],
		['quotes in the text', 'const c = |', '"""\na "b" c', 'const c = """\n\ta "b" c|'],
	]) {
		test(name, async () => {
			assert.strictEqual(await typed(text, keys), want);
		});
	}
});
