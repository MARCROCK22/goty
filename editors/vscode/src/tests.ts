import * as cp from 'child_process';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';
import { Block, buildFailure, Failure, failures, includes, parseEnv, parseEvent, parseProfile, selection, skipping, TestEvent, TextEvents } from './gotest';

// The tests of the workspace, in _test.go files and in _test.gty ones: the
// buttons over each one, the icons beside them and the Testing view. vscode-go
// finds none without its language server, which this extension turns off, and
// would run them with the go command, which does not see .gty files.
//
// gopls says which ones there are, through goty-lsp, and goty test runs them.

// A Package is one with tests. Those of package p_test are in that of p.
interface Package {
	path: string; // import path
	dir: string;
	module: string; // the path of its module, or that of the package if it has none
	root: string; // the directory of module: goty runs there
	item: vscode.TestItem;
	tests: Map<string, vscode.TestItem>; // by name, such as TestPort/zero
}

// A Selection has what to run of a package.
interface Selection {
	pkg: Package;
	names?: string[]; // all the tests, without the benchmarks, if there are none
	skip: string[];
}

// What gopls's command gopls.packages returns.
interface PackagesResult {
	Packages?: {
		Path: string;
		ModulePath: string;
		ForTest: string;
		TestFiles?: { URI: string; Tests?: { Name: string; Loc: { uri: string; range: vscode.Range } }[] }[];
	}[];
	Module?: { [path: string]: { GoMod: string } };
}

type Kind = 'run' | 'debug' | 'coverage';

// What happened to each test, by the id of its item.
export type Results = { [id: string]: 'passed' | 'failed' | 'skipped' | 'errored' };

const testFiles = '**/*_test.{go,gty,goty}';

const isTestFile = (uri: vscode.Uri): boolean => uri.scheme === 'file' && /_test\.(go|gty|goty)$/.test(uri.path);

export interface Tools {
	// command runs a command of gopls, or returns undefined if there is no server.
	command(name: string, arg: unknown): Promise<unknown>;
	// goty returns the path of goty. If it is not there, it says so.
	goty(): string | undefined;
}

export class Tests implements vscode.Disposable, vscode.CodeLensProvider {
	readonly controller = vscode.tests.createTestController('goty', 'Goty');
	private readonly packages = new Map<string, Package>();
	private readonly profiles: { [kind in Kind]: vscode.TestRunProfile };
	private readonly changed = new vscode.EventEmitter<void>();
	readonly onDidChangeCodeLenses = this.changed.event;
	private readonly blocks = new WeakMap<vscode.FileCoverage, Block[]>();
	private readonly disposables: vscode.Disposable[] = [];
	private stale = false;
	private refreshing: Promise<void> | undefined;
	private timer: NodeJS.Timeout | undefined;

	constructor(private readonly tools: Tools) {
		const profile = (label: string, kind: vscode.TestRunProfileKind, name: Kind): vscode.TestRunProfile =>
			this.controller.createRunProfile(label, kind, async (request, token) => void (await this.run(request, name, token)), true);
		this.profiles = {
			run: profile('Run', vscode.TestRunProfileKind.Run, 'run'),
			debug: profile('Debug', vscode.TestRunProfileKind.Debug, 'debug'),
			coverage: profile('Run with Coverage', vscode.TestRunProfileKind.Coverage, 'coverage'),
		};
		this.profiles.coverage.loadDetailedCoverage = (_run, file) => this.details(file);
		this.controller.refreshHandler = () => this.refresh();

		const soon = (uri: vscode.Uri, ms: number): void => {
			if (isTestFile(uri)) {
				clearTimeout(this.timer);
				this.timer = setTimeout(() => void this.refresh(), ms);
			}
		};
		const watcher = vscode.workspace.createFileSystemWatcher(testFiles);
		this.disposables.push(
			this.controller,
			this.changed,
			watcher,
			watcher.onDidCreate((uri) => soon(uri, 500)),
			watcher.onDidChange((uri) => soon(uri, 500)),
			watcher.onDidDelete((uri) => soon(uri, 500)),
			vscode.workspace.onDidOpenTextDocument((d) => soon(d.uri, 0)),
			vscode.workspace.onDidChangeTextDocument((e) => e.contentChanges.length > 0 && soon(e.document.uri, 500)),
			vscode.languages.registerCodeLensProvider(
				['go', 'goty'].map((language) => ({ scheme: 'file', language, pattern: testFiles })),
				this,
			),
			// The buttons. They return the Results.
			vscode.commands.registerCommand('goty.test', async (pkg: string, names?: string[], kind: Kind = 'run') => {
				const p = this.packages.get(pkg);
				const items = names?.map((name) => p?.tests.get(name)).filter((item) => item !== undefined) ?? (p ? [p.item] : []);
				if (items.length === 0) {
					return {};
				}
				if (vscode.workspace.getConfiguration('testing').get<string>('saveBeforeTest') !== 'never') {
					await vscode.workspace.saveAll(false);
				}
				return this.run(new vscode.TestRunRequest(items, undefined, this.profiles[kind]), kind);
			}),
		);
	}

	dispose(): void {
		clearTimeout(this.timer);
		this.disposables.forEach((d) => d.dispose());
	}

	// refresh asks gopls for the tests again. While it answers, others wait for
	// one more time, which is the same for all.
	refresh(): Promise<void> {
		this.stale = true;
		return (this.refreshing ??= this.find().finally(() => (this.refreshing = undefined)));
	}

	private async find(): Promise<void> {
		while (this.stale) {
			this.stale = false;
			const folders = (vscode.workspace.workspaceFolders ?? []).filter((f) => f.uri.scheme === 'file');
			try {
				const arg = { Files: folders.map((f) => f.uri.toString()), Recursive: true, Mode: 1 /* with their tests */ };
				const result = await this.tools.command('gopls.packages', arg);
				if (result) {
					this.update(result as PackagesResult);
				}
			} catch {
				// The server stopped, or the workspace has errors: the ones there were stay.
			}
		}
	}

	// update changes the items for what gopls found. Those that are still there
	// keep what happened to them.
	private update(result: PackagesResult): void {
		const found = new Map<string, { module: string; root: string; dir: string; tests: Map<string, { uri: vscode.Uri; range: vscode.Range }> }>();
		for (const p of result.Packages ?? []) {
			for (const file of p.TestFiles ?? []) {
				const uri = vscode.Uri.parse(file.URI), dir = path.dirname(uri.fsPath);
				const goMod = result.Module?.[p.ModulePath]?.GoMod;
				const importPath = p.ForTest || p.Path;
				let pkg = found.get(importPath);
				if (!pkg) {
					const module = goMod ? { module: p.ModulePath, root: path.dirname(vscode.Uri.parse(goMod).fsPath) } : { module: importPath, root: dir };
					found.set(importPath, (pkg = { ...module, dir, tests: new Map() }));
				}
				for (const { Name, Loc } of file.Tests ?? []) {
					const { start, end } = Loc.range;
					pkg.tests.set(Name, { uri, range: new vscode.Range(start.line, start.character, end.line, end.character) });
				}
			}
		}
		for (const name of this.packages.keys()) {
			if (!found.has(name)) {
				this.packages.delete(name);
			}
		}
		for (const [name, { module, root, dir, tests }] of found) {
			const old = this.packages.get(name);
			const uri = vscode.Uri.file(dir);
			const item = old?.item.uri?.toString() === uri.toString() ? old.item : this.controller.createTestItem(name, name, uri);
			const pkg: Package = { path: name, module, root, dir, item, tests: new Map() };
			const children = new Map<vscode.TestItem, vscode.TestItem[]>([[item, []]]);
			for (const [test, at] of tests) { // a test comes before its subtests
				const before = old?.tests.get(test);
				const { id, parent, label } = this.place(pkg, test);
				const child = before?.uri?.toString() === at.uri.toString() ? before : this.controller.createTestItem(id, label, at.uri);
				child.range = at.range;
				child.sortText = `${path.basename(at.uri.path)} ${String(at.range.start.line).padStart(7, '0')}`;
				if (parent === item) {
					child.description = path.basename(at.uri.path);
				}
				pkg.tests.set(test, child);
				children.set(child, []);
				children.get(parent)?.push(child);
			}
			// The subtests that only a run found have no range.
			for (const [test, child] of old?.tests ?? []) {
				const { parent } = this.place(pkg, test);
				if (!child.range && !pkg.tests.has(test) && parent !== item) {
					pkg.tests.set(test, child);
					children.set(child, []);
					children.get(parent)?.push(child);
				}
			}
			children.forEach((list, parent) => parent.children.replace(list));
			this.packages.set(name, pkg);
		}
		this.controller.items.replace([...this.packages.values()].map((p) => p.item));
		this.changed.fire();
	}

	// place returns the id of a test of pkg, the item where it goes, which is that
	// of the test that it is in or that of the package, and its name in it.
	private place(pkg: Package, name: string): { id: string; parent: vscode.TestItem; label: string } {
		const id = `${pkg.path} ${name}`;
		for (let i = name.lastIndexOf('/'); i > 0; i = name.lastIndexOf('/', i - 1)) {
			const parent = pkg.tests.get(name.slice(0, i));
			if (parent) {
				return { id, parent, label: name.slice(i + 1) };
			}
		}
		return { id, parent: pkg.item, label: name };
	}

	provideCodeLenses(document: vscode.TextDocument): vscode.CodeLens[] {
		// The setting of vscode-go for its own.
		if (vscode.workspace.getConfiguration('go', document).get<{ runtest?: boolean }>('enableCodeLens')?.runtest === false) {
			return [];
		}
		const uri = document.uri.toString();
		const lenses: vscode.CodeLens[] = [];
		for (const pkg of this.packages.values()) {
			const tests = [...pkg.tests].filter(([, item]) => item.range && item.uri?.toString() === uri);
			if (tests.length === 0) {
				continue;
			}
			const add = (range: vscode.Range, title: string, ...args: [names?: string[], kind?: Kind]): void => {
				lenses.push(new vscode.CodeLens(range, { title, command: 'goty.test', arguments: [pkg.path, ...args] }));
			};
			const clause = document.positionAt(Math.max(0, document.getText().search(/^package\b/m)));
			add(new vscode.Range(clause, clause), 'run package tests');
			const names = tests.map(([name]) => name).filter((name) => !name.includes('/'));
			const inFile = names.filter((name) => !name.startsWith('Benchmark')), benchmarks = names.filter((name) => name.startsWith('Benchmark'));
			if (inFile.length > 0) {
				add(new vscode.Range(clause, clause), 'run file tests', inFile);
			}
			if (benchmarks.length > 0) {
				add(new vscode.Range(clause, clause), 'run file benchmarks', benchmarks);
			}
			for (const [name, item] of tests) {
				const what = name.startsWith('Benchmark') ? 'benchmark' : 'test';
				add(item.range!, `run ${what}`, [name]);
				add(item.range!, `debug ${what}`, [name], 'debug');
			}
		}
		return lenses;
	}

	private packageOf(item: vscode.TestItem): Package | undefined {
		return this.packages.get(item.id.split(' ')[0]);
	}

	// select returns what to run of each package for a request.
	private select(request: vscode.TestRunRequest): Selection[] {
		const list = new Map<Package, Selection>();
		const nameOf = (item: vscode.TestItem): string | undefined => item.id.split(' ')[1];
		const roots: vscode.TestItem[] = [];
		this.controller.items.forEach((item) => roots.push(item));
		for (const item of request.include ?? roots) {
			const pkg = this.packageOf(item);
			if (!pkg || request.exclude?.includes(item)) {
				continue;
			}
			const name = nameOf(item), s = list.get(pkg);
			if (name === undefined) {
				list.set(pkg, { pkg, skip: [] });
			} else if (!s) {
				list.set(pkg, { pkg, skip: [], names: [name] });
			} else {
				s.names?.push(name);
			}
		}
		for (const item of request.exclude ?? []) {
			const pkg = this.packageOf(item), name = nameOf(item);
			if (pkg && name !== undefined) {
				list.get(pkg)?.skip.push(name);
			}
		}
		return [...list.values()];
	}

	// run runs the tests of a request, and returns what happened to them.
	async run(request: vscode.TestRunRequest, kind: Kind, token?: vscode.CancellationToken): Promise<Results> {
		const goty = this.tools.goty();
		if (!goty) {
			return {};
		}
		const run = this.controller.createTestRun(request);
		const cancel = new vscode.CancellationTokenSource();
		const listeners = [token, run.token].map((t) => t?.onCancellationRequested(() => cancel.cancel()));
		const results: Results = {};
		try {
			const reports = this.select(request).map((s) => new Report(run, s, results, (name) => this.subtest(s.pkg, name)));
			if (kind === 'debug') {
				for (const r of reports) {
					if (!cancel.token.isCancellationRequested) {
						await debug(run, r, cancel.token);
					}
					r.end(cancel.token.isCancellationRequested);
				}
				return results;
			}
			// Whole packages of a module go together, so that they build and run at once.
			const groups = new Map<string, Report[]>();
			for (const r of reports) {
				const { pkg, names, skip } = r.selection;
				const key = names || skip.length > 0 ? `${pkg.root}\n${pkg.path}` : pkg.root;
				groups.set(key, [...(groups.get(key) ?? []), r]);
			}
			const files = new Map<string, Map<string, Block>>();
			for (const group of groups.values()) {
				await goTest(goty, run, group, cancel.token, kind === 'coverage' ? files : undefined);
			}
			for (const [name, blocks] of files) {
				const file = this.fileOf(name);
				if (file) {
					const list = [...blocks.values()];
					const count = (bs: Block[]): number => bs.reduce((n, b) => n + b.statements, 0);
					const coverage = new vscode.FileCoverage(file, new vscode.TestCoverageCount(count(list.filter((b) => b.count > 0)), count(list)));
					this.blocks.set(coverage, list);
					run.addCoverage(coverage);
				}
			}
			return results;
		} finally {
			listeners.forEach((l) => l?.dispose());
			run.end();
		}
	}

	// details returns the statements of a file that a run added the coverage of.
	details(file: vscode.FileCoverage): Promise<vscode.StatementCoverage[]> {
		return statements(file.uri, this.blocks.get(file) ?? []);
	}

	// subtest adds the item of a subtest that gopls did not find, as its name is not
	// a constant.
	private subtest(of: Package, name: string): vscode.TestItem | undefined {
		const pkg = this.packages.get(of.path) ?? of; // there can be a newer one
		const item = pkg.tests.get(name);
		const { id, parent, label } = this.place(pkg, name);
		if (item || parent === pkg.item) {
			return item;
		}
		const child = this.controller.createTestItem(id, label, parent.uri);
		child.sortText = `${'~'}${String(parent.children.size).padStart(7, '0')}`;
		pkg.tests.set(name, child);
		parent.children.add(child);
		return child;
	}

	// fileOf returns the file that a coverage profile names by its import path,
	// which can be of a package without tests.
	private fileOf(name: string): vscode.Uri | undefined {
		let module = '', root = '';
		for (const p of this.packages.values()) {
			if (name.startsWith(`${p.module}/`) && p.module.length > module.length) {
				({ module, root } = p);
			}
		}
		return module ? vscode.Uri.file(path.join(root, name.slice(module.length))) : undefined;
	}
}

// statements returns the statements of a file with its coverage blocks.
async function statements(uri: vscode.Uri, blocks: Block[]): Promise<vscode.StatementCoverage[]> {
	const document = await vscode.workspace.openTextDocument(uri);
	const position = (line: number, column: number): vscode.Position => {
		if (line > document.lineCount) {
			return document.lineAt(document.lineCount - 1).range.end; // the file has changed
		}
		const before = Buffer.from(document.lineAt(line - 1).text).subarray(0, column - 1);
		return new vscode.Position(line - 1, before.toString().length);
	};
	return blocks.map((b) => new vscode.StatementCoverage(b.count, new vscode.Range(position(b.startLine, b.startColumn), position(b.endLine, b.endColumn))));
}

// A Report tells VS Code what the events of a package say.
class Report {
	private readonly waiting = new Map<string, vscode.TestItem>(); // those without a result
	private readonly started = new Set<string>();
	private readonly output = new Map<string, TestEvent[]>(); // by test; that of the package is in ""
	private failed = false; // a test did

	constructor(
		private readonly run: vscode.TestRun,
		readonly selection: Selection,
		private readonly results: Results,
		private readonly subtest: (name: string) => vscode.TestItem | undefined,
	) {
		for (const [name, item] of selection.pkg.tests) {
			if (item.range && this.runs(name)) {
				this.waiting.set(name, item);
				run.enqueued(item);
			}
		}
	}

	private runs(name: string): boolean {
		const { names, skip } = this.selection;
		return (names ? includes(names, name) : !name.startsWith('Benchmark')) && !includes(skip, name);
	}

	event(e: TestEvent, build: (importPath: string) => string | undefined): void {
		const name = e.Test ?? '';
		// The test around one that runs alone runs too, and only for that.
		const item = name && this.runs(name) ? (this.selection.pkg.tests.get(name) ?? this.subtest(name)) : undefined;
		if (e.Output !== undefined) {
			const list = this.output.get(name) ?? [];
			list.push(e);
			this.output.set(name, list);
			print(this.run, e.Output, item);
		}
		const ms = e.Elapsed === undefined ? undefined : e.Elapsed * 1000;
		if (!name) {
			if (e.Action === 'pass' || e.Action === 'skip') {
				this.end();
			} else if (e.Action === 'fail') {
				const text = e.FailedBuild === undefined ? undefined : build(e.FailedBuild);
				if (text !== undefined) {
					this.error(buildFailure(text));
				} else if (this.failed) {
					this.end();
				} else {
					const text = (this.output.get('') ?? []).map((e) => e.Output).join('').trim();
					this.error({ text: text || 'the tests did not end' });
				}
			}
			return;
		}
		if (!item) {
			this.failed ||= e.Action === 'fail';
			return;
		}
		switch (e.Action) {
			case 'run':
				this.started.add(name);
				this.run.started(item);
				break;
			case 'pass':
				this.waiting.delete(name);
				this.results[item.id] = 'passed';
				this.run.passed(item, ms);
				break;
			case 'skip':
				this.waiting.delete(name);
				this.results[item.id] = 'skipped';
				this.run.skipped(item);
				break;
			case 'fail':
				this.failed = true;
				this.waiting.delete(name);
				this.results[item.id] = 'failed';
				this.run.failed(item, failures(this.output.get(name) ?? []).map((f) => this.message(f, item)), ms);
		}
	}

	// error says that the tests without a result could not run, or did not end.
	error(f: Failure): void {
		for (const [, item] of this.waiting) {
			this.results[item.id] = 'errored';
			this.run.errored(item, this.message(f, item));
		}
		this.waiting.clear();
	}

	// end gives a result to the tests that have none. There is no event for the
	// end of a benchmark, and the other ones did not run, such as an example
	// without an output.
	end(cancelled = false): void {
		for (const [name, item] of this.waiting) {
			const passed = !cancelled && this.started.has(name) && name.startsWith('Benchmark');
			this.results[item.id] = passed ? 'passed' : 'skipped';
			if (passed) {
				this.run.passed(item);
			} else {
				this.run.skipped(item);
			}
		}
		this.waiting.clear();
	}

	private message(f: Failure, item: vscode.TestItem): vscode.TestMessage {
		const m = new vscode.TestMessage(f.text.replace(/\r?\n/g, '\r\n'));
		// The errors of a build are relative to where goty ran, and the messages
		// of a test have only the name of the file.
		const { pkg } = this.selection;
		const file = f.file === undefined ? undefined : [pkg.dir, pkg.root].map((dir) => path.resolve(dir, f.file!)).find((name) => fs.existsSync(name));
		if (file && f.line) {
			m.location = new vscode.Location(vscode.Uri.file(file), new vscode.Position(f.line - 1, 0));
		} else if (item.uri && item.range) {
			m.location = new vscode.Location(item.uri, item.range.start);
		}
		return m;
	}
}

function print(run: vscode.TestRun, text: string, item?: vscode.TestItem): void {
	run.appendOutput(text.replace(/\r?\n/g, '\r\n'), undefined, item);
}

// goTest runs go test for packages of the same module, and adds to files the
// coverage if there are any.
async function goTest(goty: string, run: vscode.TestRun, reports: Report[], token: vscode.CancellationToken, files?: Map<string, Map<string, Block>>): Promise<void> {
	const { pkg, names, skip } = reports[0].selection;
	const { flags, args: own, timeout, env } = settings(pkg);
	const args = ['test', '-json', ...flags, ...(names ? selection(names) : []), ...skipping(skip)];
	if (timeout && !names?.some((name) => name.startsWith('Benchmark'))) {
		args.push(`-timeout=${timeout}`); // as vscode-go: the benchmarks take what they need
	}
	const dir = files && (await fs.promises.mkdtemp(path.join(os.tmpdir(), 'goty-cover-')));
	const profile = dir && path.join(dir, 'cover.out');
	if (profile) {
		args.push(`-coverprofile=${profile}`);
	}
	args.push(...reports.map((r) => r.selection.pkg.path), ...(own.length > 0 ? ['-args', ...own] : []));

	const builds = new Map<string, string>();
	const byPath = new Map(reports.map((r) => [r.selection.pkg.path, r]));
	const event = (line: string): void => {
		const e = parseEvent(line);
		const report = e.Package === undefined ? undefined : byPath.get(e.Package);
		if (e.ImportPath !== undefined && e.Output !== undefined) {
			builds.set(e.ImportPath, (builds.get(e.ImportPath) ?? '') + e.Output);
		}
		if (report) {
			report.event(e, (importPath) => builds.get(importPath));
		} else if (e.Output !== undefined) {
			print(run, e.Output);
		}
	};
	let stderr = '';
	try {
		if (!token.isCancellationRequested) {
			print(run, `${[goty, ...args].join(' ')}\n`);
			await spawn(goty, args, { cwd: pkg.root, env }, token, event, (text) => {
				stderr += text;
				print(run, text);
			});
		}
		if (profile && files) {
			parseProfile(await fs.promises.readFile(profile, 'utf8').catch(() => ''), files);
		}
	} catch (err) {
		stderr += String(err);
	} finally {
		if (dir) {
			await fs.promises.rm(dir, { recursive: true, force: true });
		}
	}
	// goty may not have got to run the tests, for example for a wrong flag.
	for (const r of reports) {
		if (token.isCancellationRequested) {
			r.end(true);
		} else {
			r.error({ text: stderr.trim() || 'goty test ended without running it' });
		}
	}
}

// spawn runs a command up to its end, and calls line with each line of its
// output. When token is cancelled, it ends the command and those that it ran.
function spawn(command: string, args: string[], options: cp.SpawnOptions, token: vscode.CancellationToken, line: (s: string) => void, stderr: (s: string) => void): Promise<void> {
	return new Promise((resolve, reject) => {
		// On Unix it has a group of its own, with the program of the tests.
		const p = cp.spawn(command, args, { ...options, detached: process.platform !== 'win32', stdio: ['ignore', 'pipe', 'pipe'] });
		const cancel = token.onCancellationRequested(() => {
			if (p.pid === undefined) {
				return;
			}
			if (process.platform === 'win32') {
				cp.spawn('taskkill', ['/pid', String(p.pid), '/T', '/F']).on('error', () => p.kill());
				return;
			}
			try {
				process.kill(-p.pid, 'SIGKILL');
			} catch {
				// it has ended
			}
		});
		let rest = '';
		p.stdout!.setEncoding('utf8').on('data', (text: string) => {
			const lines = (rest + text).split('\n');
			rest = lines.pop()!;
			lines.forEach(line);
		});
		p.stderr!.setEncoding('utf8').on('data', stderr);
		p.on('error', (err) => {
			cancel.dispose();
			reject(err);
		});
		p.on('close', () => {
			cancel.dispose();
			if (rest) {
				line(rest);
			}
			resolve();
		});
	});
}

// settings returns the flags of go test for the tests of a package, the
// arguments for the program of the tests, and the environment: those of
// vscode-go's settings for its own buttons.
function settings(pkg: Package): { flags: string[]; args: string[]; timeout?: string; env: NodeJS.ProcessEnv } {
	const uri = vscode.Uri.file(pkg.dir);
	const go = vscode.workspace.getConfiguration('go', uri);
	const folder = vscode.workspace.getWorkspaceFolder(uri)?.uri.fsPath ?? pkg.root;
	const resolve = (s: string): string =>
		s.replace(/\$\{(?:workspaceFolder|workspaceRoot)\}/g, () => folder).replace(/\$\{env:([^}]+)\}/g, (_, name: string) => process.env[name] ?? '');
	const strings = (vars: object | null | undefined): [string, string][] => Object.entries(vars ?? {}).map(([k, v]) => [k, resolve(String(v))]);

	const tags = go.get<string | null>('testTags') ?? go.get<string>('buildTags') ?? '';
	const flags = (go.get<string[] | null>('testFlags') ?? go.get<string[]>('buildFlags') ?? []).map(resolve);
	const last = flags.includes('-args') ? flags.indexOf('-args') : flags.length;
	const envFile = go.get<string | null>('testEnvFile');
	let fromFile = {};
	if (envFile) {
		try {
			fromFile = parseEnv(fs.readFileSync(resolve(envFile), 'utf8'));
		} catch {
			// as vscode-go: without it
		}
	}
	return {
		flags: [...(tags ? [`-tags=${tags}`] : []), ...flags.slice(0, last)],
		args: flags.slice(last + 1),
		timeout: go.get<string>('testTimeout'),
		env: { ...process.env, ...Object.fromEntries([...strings(go.get('toolsEnvVars')), ...strings(fromFile), ...strings(go.get('testEnvVars'))]) },
	};
}

// debug runs the tests of a package with the debugger of vscode-go, up to the
// end of the session. GoDebugConfigurationProvider makes it build with goty.
async function debug(run: vscode.TestRun, report: Report, token: vscode.CancellationToken): Promise<void> {
	if (!vscode.extensions.getExtension('golang.go')) {
		const message = 'To debug, Goty needs the Go extension (golang.go), whose debugger is Delve.';
		void vscode.window.showErrorMessage(`Goty: ${message}`);
		report.error({ text: message });
		return;
	}
	const { pkg, names, skip } = report.selection;
	const { flags, args, env } = settings(pkg);
	const id = `${Date.now()} ${pkg.path}`;
	const text = new TextEvents(pkg.path);
	let rest = '', all = '';
	let session: vscode.DebugSession | undefined;
	let ended = (): void => {};
	const end = new Promise<void>((resolve) => (ended = resolve));
	const isOurs = (s: vscode.DebugSession): boolean => s.configuration.gotyTests === id;
	const listeners = [
		vscode.debug.registerDebugAdapterTrackerFactory('go', {
			createDebugAdapterTracker: (s) =>
				!isOurs(s) ? undefined : {
					onDidSendMessage: (m) => {
						if (m.type !== 'event' || m.event !== 'output' || typeof m.body?.output !== 'string') {
							return;
						}
						all += m.body.output;
						const lines = (rest + m.body.output).split(/\r?\n/);
						rest = lines.pop()!;
						lines.flatMap((line) => text.parse(line)).forEach((e) => report.event(e, () => undefined));
					},
				},
		}),
		vscode.debug.onDidStartDebugSession((s) => {
			if (isOurs(s)) {
				session = s;
			}
		}),
		vscode.debug.onDidTerminateDebugSession((s) => {
			if (isOurs(s)) {
				ended();
			}
		}),
		token.onCancellationRequested(() => {
			void vscode.debug.stopDebugging(session);
			ended();
		}),
	];
	try {
		const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(pkg.dir));
		const config: vscode.DebugConfiguration = {
			type: 'go',
			request: 'launch',
			name: `Debug ${names?.join(', ') ?? pkg.path}`,
			mode: 'test',
			program: pkg.dir,
			args: ['-test.v', ...(names ? selection(names, 'test.') : []), ...skipping(skip, 'test.'), ...args],
			env: Object.fromEntries(Object.entries(env).filter(([name, value]) => process.env[name] !== value)),
			gotyTests: id,
			buildFlags: flags.join(' '),
		};
		if (await vscode.debug.startDebugging(folder, config, { testRun: run })) {
			await end;
		}
		if (!token.isCancellationRequested && !/^(=== RUN|PASS|FAIL)/m.test(all)) {
			report.error({ ...buildFailure(all), text: all.trim() || 'the debugger did not start' });
		}
	} finally {
		listeners.forEach((l) => l.dispose());
	}
}
