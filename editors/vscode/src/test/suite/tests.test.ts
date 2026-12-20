import * as assert from 'assert';
import * as path from 'path';
import * as vscode from 'vscode';
import { Results, Tests } from '../../tests';
import { file, waitFor } from './util';

const withGo = process.env.GOTY_VSCODE_GO === '1';

// These tests run the ones of packages in test-fixtures/workspace.
suite('tests of the workspace', () => {
	let tests: Tests;

	// labels returns those of some items and of the ones in them.
	const labels = (items: vscode.TestItemCollection): string[] => {
		const list: vscode.TestItem[] = [];
		items.forEach((item) => list.push(item));
		return list.sort((a, b) => ((a.sortText ?? '') < (b.sortText ?? '') ? -1 : 1)).flatMap((item) => [item.label, ...labels(item.children).map((s) => `  ${s}`)]);
	};
	const pkg = (dir: string): vscode.TestItem | undefined => tests.controller.items.get(file(dir).toString());
	const item = (dir: string, name: string): vscode.TestItem => {
		const parent = name.includes('/') ? item(dir, name.slice(0, name.lastIndexOf('/'))) : pkg(dir);
		const child = parent?.children.get(`${file(dir)} ${name}`);
		assert.ok(child, `no ${name} in ${dir}`);
		return child;
	};
	// short returns results with the directories from that of the workspace.
	const short = (results: Results): Results =>
		Object.fromEntries(Object.entries(results).map(([id, result]) => [id.replace(`${file('')}`.replace(/\/?$/, '/'), ''), result]));

	// lenses returns the buttons of a file, as "line: title".
	async function lenses(name: string): Promise<Map<string, vscode.Command>> {
		await vscode.window.showTextDocument(file(name));
		return waitFor(`the buttons of ${name}`, async () => {
			const list = await vscode.commands.executeCommand<vscode.CodeLens[]>('vscode.executeCodeLensProvider', file(name), 100);
			const ours = list.filter((l) => l.command?.command === 'goty.test');
			return ours.length > 0 ? new Map(ours.map((l) => [`${l.range.start.line + 1}: ${l.command!.title}`, l.command!])) : undefined;
		});
	}

	async function press(name: string, button: string): Promise<Results> {
		const command = (await lenses(name)).get(button);
		assert.ok(command, `no "${button}" in ${name}`);
		return short(await vscode.commands.executeCommand<Results>(command.command, ...(command.arguments ?? [])));
	}

	suiteSetup(async () => {
		tests = (await vscode.extensions.getExtension('goty.goty')!.activate()).tests;
		await waitFor('the tests', () => pkg('calc'));
	});

	test('the tests of .go and .gty files are in the Testing view', () => {
		assert.deepStrictEqual(labels(pkg('calc')!.children), ['TestMax', 'TestPort', '  é_nil', '  later', 'BenchmarkPort', 'ExamplePort']);
		assert.deepStrictEqual(labels(pkg('fails')!.children), ['TestName', '  same', '  ok', 'TestPanic', 'TestOther']);
		assert.strictEqual(pkg('app'), undefined);
	});

	test('there are buttons over the tests of .go and .gty files', async () => {
		assert.deepStrictEqual([...(await lenses('calc/calc_test.go')).keys()], ['1: run package tests', '1: run file tests', '5: run test', '5: debug test']);
		assert.deepStrictEqual([...(await lenses('calc/port_test.gty')).keys()], [
			'1: run package tests', '1: run file tests', '1: run file benchmarks', '8: run test', '8: debug test', '9: run test', '9: debug test',
			'14: run test', '14: debug test', '17: run benchmark', '17: debug benchmark', '23: run test', '23: debug test',
		]);
	});

	test('the buttons run the tests with goty', async () => {
		assert.deepStrictEqual(await press('calc/port_test.gty', '9: run test'), { 'calc TestPort/é_nil': 'passed' });
		assert.deepStrictEqual(await press('calc/port_test.gty', '8: run test'), {
			'calc TestPort/é_nil': 'passed', 'calc TestPort/later': 'skipped', 'calc TestPort': 'passed',
		});
		assert.deepStrictEqual(await press('calc/port_test.gty', '17: run benchmark'), { 'calc BenchmarkPort': 'passed' });
		assert.deepStrictEqual(await press('calc/port_test.gty', '23: run test'), { 'calc ExamplePort': 'passed' });
		assert.deepStrictEqual(Object.keys(await press('calc/port_test.gty', '1: run file tests')).sort(), [
			'calc ExamplePort', 'calc TestPort', 'calc TestPort/later', 'calc TestPort/é_nil',
		]);
		// The names of these subtests are not constants.
		assert.deepStrictEqual(await press('calc/calc_test.go', '5: run test'), {
			'calc TestMax/one': 'passed', 'calc TestMax/two_words': 'passed', 'calc TestMax': 'passed',
		});
		assert.deepStrictEqual(labels(pkg('calc')!.children).slice(0, 3), ['TestMax', '  one', '  two_words']);
		await tests.refresh();
		assert.deepStrictEqual(labels(pkg('calc')!.children).slice(0, 3), ['TestMax', '  one', '  two_words']);
	});

	// run runs the tests as the Testing view does, and returns what it shows of them.
	async function run(request: vscode.TestRunRequest, kind: 'run' | 'debug' | 'coverage', token?: vscode.CancellationToken, started?: (name: string) => void): Promise<{ results: Results; messages: string[]; output: string; coverage: vscode.FileCoverage[] }> {
		const messages: string[] = [], coverage: vscode.FileCoverage[] = [];
		let output = '';
		const create = tests.controller.createTestRun;
		tests.controller.createTestRun = (...args) => {
			const r = create.apply(tests.controller, args);
			const show = (what: string, item: vscode.TestItem, m: vscode.TestMessage | readonly vscode.TestMessage[]): void => {
				for (const { message, location } of Array.isArray(m) ? m : [m]) {
					messages.push(`${what} ${item.label}: ${location ? `${vscode.workspace.asRelativePath(location.uri)}:${location.range.start.line + 1}: ` : ''}${message.replace(/\r\n/g, '|')}`);
				}
			};
			const spied: Partial<vscode.TestRun> = {
				token: r.token,
				started: (item) => (started?.(item.label), r.started(item)),
				failed: (item, m, ms) => (show('failed', item, m), r.failed(item, m, ms)),
				errored: (item, m, ms) => (show('errored', item, m), r.errored(item, m, ms)),
				appendOutput: (text, ...rest) => ((output += text), r.appendOutput(text, ...rest)),
				addCoverage: (c) => (coverage.push(c), r.addCoverage(c)),
			};
			return new Proxy(r, { get: (o, k) => Reflect.get(spied, k) ?? ((f) => (typeof f === 'function' ? f.bind(o) : f))(Reflect.get(o, k)) });
		};
		try {
			const results = short(await tests.run(request, kind, token));
			return { results, messages, output, coverage };
		} finally {
			tests.controller.createTestRun = create;
		}
	}

	test('what fails has its message at its place', async () => {
		const { results, messages } = await run(new vscode.TestRunRequest([pkg('fails')!]), 'run');
		assert.deepStrictEqual(results, {
			'fails TestName/same': 'failed',
			'fails TestName/ok': 'passed',
			'fails TestName': 'failed',
			'fails TestPanic': 'failed',
			'fails TestOther': 'skipped', // the program ended before
		});
		assert.strictEqual(messages[0], 'failed same: fails/fails_test.gty:8: got nobody|want somebody');
		assert.match(messages[1], /^failed TestPanic: fails\/fails_test\.gty:13: panic: runtime error: index out of range/);
		assert.strictEqual(messages.length, 2);
	});

	test('a package that does not build says why', async () => {
		const { results, messages } = await run(new vscode.TestRunRequest([pkg('bad')!]), 'run');
		assert.deepStrictEqual(results, { 'bad TestBad': 'errored' });
		assert.match(messages[0], /^errored TestBad: bad\/bad\.gty:\d+: # example\.com\/m\/bad/);
	});

	test('a program that dies fails the test that was running', async () => {
		const all = await run(new vscode.TestRunRequest([pkg('dies')!]), 'run');
		assert.deepStrictEqual(all.results, {
			'dies TestBefore': 'passed', 'dies TestSetup': 'failed', 'dies TestDies/in': 'failed', 'dies TestDies': 'failed', 'dies TestSetup/sub': 'skipped', 'dies TestAfter': 'skipped',
		});
		assert.strictEqual(all.messages.length, 2, all.messages.join('\n'));
		assert.strictEqual(all.messages[0], 'failed TestSetup: dies/dies_test.gty:12: there is no server');
		assert.match(all.messages[1], /^failed in: dies\/dies_test\.gty:17: \S+ \S+ no more$/);

		// The message is that of the test around it.
		const sub = await run(new vscode.TestRunRequest([item('dies', 'TestSetup/sub')]), 'run');
		assert.deepStrictEqual(sub.results, { 'dies TestSetup/sub': 'failed' });
		assert.deepStrictEqual(sub.messages, ['failed sub: dies/dies_test.gty:12: there is no server']);

		const main = await run(new vscode.TestRunRequest([pkg('teardown')!]), 'run');
		assert.deepStrictEqual(main.results, { 'teardown TestOpen': 'passed', teardown: 'errored' });
		assert.match(main.messages[0], /^errored example\.com\/m\/teardown: PASS\|something is still open/);
	});

	test('a benchmark can fail', async () => {
		assert.deepStrictEqual(await press('dies/dies_test.gty', '1: run file benchmarks'), { 'dies BenchmarkLate': 'failed', 'dies BenchmarkGood': 'passed' });
		const { results } = await run(new vscode.TestRunRequest([pkg('calc')!, item('calc', 'BenchmarkPort')]), 'run');
		assert.strictEqual(results['calc BenchmarkPort'], 'passed');
		assert.strictEqual(results['calc TestMax'], 'passed');
	});

	test('some tests run and others do not', async () => {
		const same = item('fails', 'TestName/same'), panics = item('fails', 'TestPanic');
		const { results, output } = await run(new vscode.TestRunRequest(undefined, [same, panics, ...['bad', 'slow', 'dies', 'teardown'].map((name) => pkg(name)!)]), 'run');
		assert.deepStrictEqual(Object.keys(results).filter((id) => id.includes('fails')).sort(), [
			'fails TestName', 'fails TestName/ok', 'fails TestOther',
		]);
		assert.deepStrictEqual([...new Set(Object.entries(results).map(([id, r]) => `${id} ${r}`))].filter((s) => !s.endsWith(' passed')).sort(), ['calc TestPort/later skipped', 'settings TestSettings skipped']);
		assert.ok(output.includes('-skip='), output);
	});

	test('a run has the coverage of the .gty files', async () => {
		const max = item('calc', 'TestMax');
		const { coverage } = await run(new vscode.TestRunRequest([max]), 'coverage');
		assert.deepStrictEqual(coverage.map((c) => vscode.workspace.asRelativePath(c.uri)), ['calc/calc.gty']);
		assert.deepStrictEqual({ ...coverage[0].statementCoverage }, { covered: 2, total: 5 });
		const detail = await tests.details(coverage[0]);
		const lines = detail.map((d) => `${(d.location as vscode.Range).start.line + 1}: ${d.executed}`);
		assert.deepStrictEqual(lines, ['3: 0', '3: 0', '6: 1', '7: 0', '9: 1']); // line 3 has the two sides of ??
	});

	test('the tests change with the text', async () => {
		const editor = await vscode.window.showTextDocument(file('calc/port_test.gty'));
		const end = editor.document.lineAt(editor.document.lineCount - 1).range.end;
		await editor.edit((e) => e.insert(end, '\nfunc TestNew(t *testing.T) { Port(nil) ?? 1 }\n'));
		try {
			await waitFor('the new test', () => pkg('calc')!.children.get(`${file('calc')} TestNew`));
		} finally {
			await vscode.commands.executeCommand('workbench.action.files.revert');
		}
		await waitFor('the new test to go away', () => (pkg('calc')!.children.get(`${file('calc')} TestNew`) ? undefined : true));
	});

	test('a subtest with another name takes the place of the old one', async () => {
		const editor = await vscode.window.showTextDocument(file('calc/calc_test.go'));
		const replace = async (old: string, name: string): Promise<void> => {
			const at = editor.document.getText().indexOf(old);
			await editor.edit((e) => e.replace(new vscode.Range(editor.document.positionAt(at), editor.document.positionAt(at + old.length)), name));
		};
		const button = [...(await lenses('calc/calc_test.go')).keys()].find((s) => s.endsWith('run test'))!;
		await replace('two words', 'other');
		try {
			await press('calc/calc_test.go', button); // it saves the file
			assert.deepStrictEqual(labels(item('calc', 'TestMax').children), ['one', 'other']);
		} finally {
			await replace('other', 'two words');
			await editor.document.save();
		}
	});

	test('the tests after a statement that is not finished stay', async () => {
		const editor = await vscode.window.showTextDocument(file('dies/dies_test.gty'));
		const before = labels(pkg('dies')!.children);
		await editor.edit((e) => e.insert(new vscode.Position(7, 0), '\nfunc TestNew(t *testing.T) { x := if t.Name( \n\n'));
		try {
			await new Promise((resolve) => setTimeout(resolve, 1500));
			await tests.refresh();
			assert.deepStrictEqual(labels(pkg('dies')!.children).filter((s) => s !== 'TestNew'), before);
			assert.strictEqual(item('dies', 'TestDies/in').range?.start.line, 16 + 3);
		} finally {
			await vscode.commands.executeCommand('workbench.action.files.revert');
		}
	});

	test('a copy of the module has its own tests', async () => {
		const write = (name: string, text: string): Thenable<void> => vscode.workspace.fs.writeFile(file(name), Buffer.from(text));
		await write('copy/go.mod', 'module example.com/m\n\ngo 1.27\n');
		await write('copy/calc/calc.gty', 'package calc\n\nfunc Min(a, b int) int { return if a < b { a } else { b } }\n');
		await write('copy/calc/calc_test.gty', 'package calc\n\nimport "testing"\n\nfunc TestMin(t *testing.T) {\n\tif Min(1, 2) != 1 {\n\t\tt.Fatal()\n\t}\n}\n');
		try {
			assert.deepStrictEqual(await press('copy/calc/calc_test.gty', '5: run test'), { 'copy/calc TestMin': 'passed' });
			const { coverage } = await run(new vscode.TestRunRequest([pkg('copy/calc')!]), 'coverage');
			assert.deepStrictEqual(coverage.map((c) => vscode.workspace.asRelativePath(c.uri)), ['copy/calc/calc.gty']);
			assert.deepStrictEqual(await press('calc/port_test.gty', '9: run test'), { 'calc TestPort/é_nil': 'passed' });
		} finally {
			await vscode.commands.executeCommand('workbench.action.closeAllEditors');
			await vscode.workspace.fs.delete(file('copy'), { recursive: true });
		}
		await waitFor('the copy to go away', () => (pkg('copy/calc') ? undefined : true));
		assert.ok(pkg('calc'));
	});

	test('a run ends when it is canceled', async () => {
		const cancel = new vscode.CancellationTokenSource();
		const { results } = await run(new vscode.TestRunRequest([pkg('slow')!]), 'run', cancel.token, (name) => name === 'TestSlow' && cancel.cancel());
		assert.deepStrictEqual(results, { 'slow TestSlow': 'skipped' });
	});

	test('a button debugs a test of a .gty file', async function () {
		if (!withGo) {
			this.skip();
		}
		const calc = file('calc/calc.gty');
		const stops: { line: number; path?: string }[] = [];
		const tracker = vscode.debug.registerDebugAdapterTrackerFactory('go', {
			createDebugAdapterTracker: (session) => ({
				onDidSendMessage: async (m) => {
					if (m.type === 'event' && m.event === 'stopped') {
						const { threadId } = m.body;
						const r = await session.customRequest('stackTrace', { threadId, startFrame: 0, levels: 1 });
						stops.push({ line: r.stackFrames[0].line, path: r.stackFrames[0].source?.path });
						await session.customRequest('continue', { threadId });
					}
				},
			}),
		});
		const bp = new vscode.SourceBreakpoint(new vscode.Location(calc, new vscode.Position(2, 0)));
		vscode.debug.addBreakpoints([bp]);
		try {
			assert.deepStrictEqual(await press('calc/port_test.gty', '9: debug test'), { 'calc TestPort/é_nil': 'passed' });
			assert.deepStrictEqual(stops, [{ line: 3, path: calc.fsPath }]);
		} finally {
			vscode.debug.removeBreakpoints([bp]);
			tracker.dispose();
		}
	});

	test('the debugger gives the results that a run does', async function () {
		if (!withGo) {
			this.skip();
		}
		assert.deepStrictEqual(await press('dies/dies_test.gty', '1: run file benchmarks'), { 'dies BenchmarkLate': 'failed', 'dies BenchmarkGood': 'passed' });
		for (const request of [
			new vscode.TestRunRequest([pkg('dies')!]),
			new vscode.TestRunRequest([item('dies', 'TestBefore'), item('dies', 'TestSetup/sub')]),
			new vscode.TestRunRequest([item('dies', 'BenchmarkGood'), item('dies', 'BenchmarkLate')]),
			new vscode.TestRunRequest([item('fails', 'TestName')]),
			new vscode.TestRunRequest([pkg('teardown')!]),
		]) {
			const want = await run(request, 'run'), got = await run(request, 'debug');
			assert.deepStrictEqual(got.results, want.results);
			const first = (m: string): string => m.replace(/\d{4}\/\d\d\/\d\d \d\d:\d\d:\d\d/, 'TIME').split('|')[0];
			assert.deepStrictEqual(got.messages.map(first), want.messages.map(first));
		}
	});

	test('canceling a test leaves the other debug sessions', async function () {
		if (!withGo) {
			this.skip();
		}
		const ended: string[] = [];
		const listener = vscode.debug.onDidTerminateDebugSession((s) => ended.push(s.name));
		try {
			const config = { name: 'other', type: 'go', request: 'launch', mode: 'test', program: path.join(file('slow').fsPath) };
			assert.ok(await vscode.debug.startDebugging(vscode.workspace.workspaceFolders![0], config));
			for (const ms of [0, 100, 1000]) {
				const cancel = new vscode.CancellationTokenSource();
				setTimeout(() => cancel.cancel(), ms);
				const { results, messages } = await run(new vscode.TestRunRequest([pkg('slow')!]), 'debug', cancel.token);
				assert.deepStrictEqual(results, { 'slow TestSlow': 'skipped' }, messages.join());
				assert.ok(!ended.includes('other'), `the other session ended after ${ms} ms`);
			}
		} finally {
			await vscode.debug.stopDebugging();
			await waitFor('the other session to end', () => (ended.includes('other') ? true : undefined));
			listener.dispose();
		}
	});

	test('the debugger says why a package does not build', async function () {
		if (!withGo) {
			this.skip();
		}
		const { results, messages } = await run(new vscode.TestRunRequest([pkg('bad')!]), 'debug');
		assert.deepStrictEqual(results, { 'bad TestBad': 'errored' });
		assert.match(messages[0], /^errored TestBad: bad\/bad\.gty:\d+: /);
	});

	test("the settings of vscode-go's tests are for these too", async function () {
		if (!withGo) {
			this.skip();
		}
		const id = 'settings TestSettings';
		const request = new vscode.TestRunRequest([pkg('settings')!]);
		assert.deepStrictEqual((await run(request, 'run')).results, { [id]: 'skipped' });
		const settings = { testFlags: ['-count=1', '-args', '-word=one two'], testEnvVars: { GOTY_TEST_WORD: 'one two' }, testTags: 'a,b' };
		const set = async (values: { [name: string]: unknown }): Promise<void> => {
			for (const [name, value] of Object.entries(values)) {
				await vscode.workspace.getConfiguration('go').update(name, value, vscode.ConfigurationTarget.Workspace);
			}
		};
		await set(settings);
		try {
			const { results, output } = await run(request, 'run');
			assert.deepStrictEqual(results, { [id]: 'passed' });
			assert.ok(output.includes('-timeout=30s -tags=a,b -count=1'), output);
			assert.deepStrictEqual((await run(request, 'debug')).results, { [id]: 'passed' });
		} finally {
			await set({ testFlags: undefined, testEnvVars: undefined, testTags: undefined });
		}
	});

	test("vscode-go's commands and view leave the tests to goty", async function () {
		if (!withGo) {
			this.skip();
		}
		const go = vscode.workspace.getConfiguration('go');
		assert.deepStrictEqual(go.inspect('alternateTools')?.workspaceValue, { go: 'goty' });
		assert.strictEqual(go.inspect('testExplorer.enable')?.workspaceValue, false);
		await vscode.window.showTextDocument(file('calc/calc_test.go'));
		assert.strictEqual(await vscode.commands.executeCommand('go.test.package'), true, 'Go: Test Package');
	});
});
