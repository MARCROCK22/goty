import * as assert from 'assert';
import * as vscode from 'vscode';
import { Results, Tests } from '../../tests';
import { file, waitFor } from './util';

const withGo = process.env.GOTY_VSCODE_GO === '1';

// These tests run the ones of calc, fails, bad, settings and slow, in test-fixtures/workspace.
suite('tests of the workspace', () => {
	let tests: Tests;

	// labels returns those of some items and of the ones in them.
	const labels = (items: vscode.TestItemCollection): string[] => {
		const list: vscode.TestItem[] = [];
		items.forEach((item) => list.push(item));
		return list.sort((a, b) => ((a.sortText ?? '') < (b.sortText ?? '') ? -1 : 1)).flatMap((item) => [item.label, ...labels(item.children).map((s) => `  ${s}`)]);
	};
	const pkg = (name: string): vscode.TestItem | undefined => tests.controller.items.get(`example.com/m/${name}`);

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
		const results = await vscode.commands.executeCommand<Results>(command.command, ...(command.arguments ?? []));
		return Object.fromEntries(Object.entries(results).map(([id, r]) => [id.replace('example.com/m/', ''), r]));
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
					messages.push(`${what} ${item.label}: ${vscode.workspace.asRelativePath(location.uri)}:${location.range.start.line + 1}: ${message.replace(/\r\n/g, '|')}`);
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
			const results = await tests.run(request, kind, token);
			return { results, messages, output, coverage };
		} finally {
			tests.controller.createTestRun = create;
		}
	}

	test('what fails has its message at its place', async () => {
		const { results, messages } = await run(new vscode.TestRunRequest([pkg('fails')!]), 'run');
		assert.deepStrictEqual(results, {
			'example.com/m/fails TestName/same': 'failed',
			'example.com/m/fails TestName/ok': 'passed',
			'example.com/m/fails TestName': 'failed',
			'example.com/m/fails TestPanic': 'failed',
			'example.com/m/fails TestOther': 'skipped', // the program ended before
		});
		assert.strictEqual(messages[0], 'failed same: fails/fails_test.gty:8: got nobody|want somebody');
		assert.match(messages[1], /^failed TestPanic: fails\/fails_test\.gty:13: panic: runtime error: index out of range/);
		assert.strictEqual(messages.length, 2);
	});

	test('a package that does not build says why', async () => {
		const { results, messages } = await run(new vscode.TestRunRequest([pkg('bad')!]), 'run');
		assert.deepStrictEqual(results, { 'example.com/m/bad TestBad': 'errored' });
		assert.match(messages[0], /^errored TestBad: bad\/bad\.gty:\d+: # example\.com\/m\/bad/);
	});

	test('some tests run and others do not', async () => {
		const same = pkg('fails')!.children.get('example.com/m/fails TestName')!.children.get('example.com/m/fails TestName/same')!;
		const panics = pkg('fails')!.children.get('example.com/m/fails TestPanic')!;
		const { results, output } = await run(new vscode.TestRunRequest(undefined, [same, panics, pkg('bad')!, pkg('slow')!]), 'run');
		assert.deepStrictEqual(Object.keys(results).filter((id) => id.includes('fails')).sort(), [
			'example.com/m/fails TestName', 'example.com/m/fails TestName/ok', 'example.com/m/fails TestOther',
		]);
		assert.deepStrictEqual([...new Set(Object.entries(results).map(([id, r]) => `${id.split('/').at(-1)} ${r}`))].filter((s) => !s.endsWith(' passed')).sort(), ['later skipped', 'settings TestSettings skipped']);
		assert.ok(output.includes('-skip='), output);
	});

	test('a run has the coverage of the .gty files', async () => {
		const max = pkg('calc')!.children.get('example.com/m/calc TestMax')!;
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
			await waitFor('the new test', () => pkg('calc')!.children.get('example.com/m/calc TestNew'));
		} finally {
			await vscode.commands.executeCommand('workbench.action.files.revert');
		}
		await waitFor('the new test to go away', () => (pkg('calc')!.children.get('example.com/m/calc TestNew') ? undefined : true));
	});

	test('a run ends when it is canceled', async () => {
		const cancel = new vscode.CancellationTokenSource();
		const { results } = await run(new vscode.TestRunRequest([pkg('slow')!]), 'run', cancel.token, (name) => name === 'TestSlow' && cancel.cancel());
		assert.deepStrictEqual(results, { 'example.com/m/slow TestSlow': 'skipped' });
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

	test('the debugger says why a package does not build', async function () {
		if (!withGo) {
			this.skip();
		}
		const { results, messages } = await run(new vscode.TestRunRequest([pkg('bad')!]), 'debug');
		assert.deepStrictEqual(results, { 'example.com/m/bad TestBad': 'errored' });
		assert.match(messages[0], /^errored TestBad: bad\/bad\.gty:\d+: /);
	});

	test("the settings of vscode-go's tests are for these too", async function () {
		if (!withGo) {
			this.skip();
		}
		const id = 'example.com/m/settings TestSettings';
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
			assert.ok(output.includes('-tags=a,b -count=1 -timeout=30s'), output);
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
