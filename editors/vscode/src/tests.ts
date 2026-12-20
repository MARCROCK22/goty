import * as cp from 'child_process';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { Writable } from 'stream';
import * as vscode from 'vscode';
import { Block, buildFailure, Failure, failures, includes, isBenchmark, isCrash, parseEnv, parseEvent, parseProfile, selection, skipping, TestEvent } from './gotest';

// The tests of the workspace, in _test.go files and in _test.gty ones: the
// buttons over each one, the icons beside them and the Testing view. vscode-go
// finds none without its language server, which this extension turns off, and
// would run them with the go command, which does not see .gty files.
//
// gopls says which ones there are, through goty-lsp, and goty test runs them.

// A Place is where a test is.
interface Place {
	uri: vscode.Uri;
	range: vscode.Range;
}

// A Directory has what gopls says about the packages of a directory with tests: p
// and p_test are one here, as they are for go test. The same package can be in two
// directories, as when the workspace has two copies of a repository.
interface Directory {
	path: string; // import path
	dir: string;
	module: string; // the path of its module, or that of the package if it has none
	root: string; // the directory of module: goty runs there
	tests: Map<string, Place>; // by name, such as TestPort/zero
}

interface Package extends Omit<Directory, 'tests'> {
	item: vscode.TestItem;
	// The subtests that gopls did not find, but a run did, have no range.
	tests: Map<string, vscode.TestItem>;
}

// A Selection has what to run of a package.
interface Selection {
	pkg: Package;
	tests?: string[]; // all if it is undefined
	benchmarks: string[];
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
}

type Kind = 'run' | 'debug' | 'coverage';

// What happened to each test, by the id of its item.
export type Results = { [id: string]: 'passed' | 'failed' | 'skipped' | 'errored' };

const testFiles = '**/*_test.{go,gty,goty}';

// Packages go by their directory, and their item has this id. That of a test has
// its name after it, with a space between them: neither has any.
const idOf = (dir: string): string => vscode.Uri.file(dir).toString();

const isTestFile = (uri: vscode.Uri): boolean => uri.scheme === 'file' && /_test\.(go|gty|goty)$/.test(uri.path);

export interface Tools {
	// command runs a command of gopls, or returns undefined if there is no server.
	command(name: string, arg: unknown): Promise<unknown>;
	// goty returns the path of goty. If it is not there, it says so.
	goty(): string | undefined;
}

export class Tests implements vscode.Disposable, vscode.CodeLensProvider {
	readonly controller = vscode.tests.createTestController('goty', 'Goty');
	private readonly packages = new Map<string, Package>(); // by idOf their directory
	private readonly running = new Set<vscode.CancellationTokenSource>();
	private readonly profiles: { [kind in Kind]: vscode.TestRunProfile };
	private readonly changed = new vscode.EventEmitter<void>();
	readonly onDidChangeCodeLenses = this.changed.event;
	private readonly blocks = new WeakMap<vscode.FileCoverage, Block[]>();
	private readonly disposables: vscode.Disposable[] = [];
	private stale = false;
	private refreshing: Promise<void> | undefined;
	private timer: NodeJS.Timeout | undefined;
	private disposed = false;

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

		const soon = (): void => {
			clearTimeout(this.timer);
			this.timer = setTimeout(() => void this.refresh(), 500);
		};
		const watcher = vscode.workspace.createFileSystemWatcher(testFiles);
		// A directory that goes away is one event, only for it.
		const deletions = vscode.workspace.createFileSystemWatcher('**', true, true, false);
		this.disposables.push(
			this.controller,
			this.changed,
			watcher,
			watcher.onDidCreate(soon),
			watcher.onDidChange(soon),
			watcher.onDidDelete(soon),
			deletions,
			deletions.onDidDelete((uri) => {
				const id = uri.toString();
				if ([...this.packages.keys()].some((dir) => dir === id || dir.startsWith(`${id}/`))) {
					soon();
				}
			}),
			vscode.workspace.onDidOpenTextDocument((d) => void this.opened(d.uri)),
			vscode.workspace.onDidChangeTextDocument((e) => {
				if (e.contentChanges.length > 0 && isTestFile(e.document.uri)) {
					soon();
				}
			}),
			vscode.languages.registerCodeLensProvider(
				['go', 'goty'].map((language) => ({ scheme: 'file', language, pattern: testFiles })),
				this,
			),
			// The buttons. They return the Results.
			vscode.commands.registerCommand('goty.test', async (dir: string, names?: string[], kind: Kind = 'run') => {
				const p = this.packages.get(dir);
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
		this.disposed = true;
		clearTimeout(this.timer);
		this.running.forEach((run) => run.cancel());
		this.disposables.forEach((d) => d.dispose());
	}

	// refresh asks gopls for the tests again. While it answers, others wait for
	// one more time, which is the same for all.
	refresh(): Promise<void> {
		this.stale = true;
		return (this.refreshing ??= this.find().finally(() => (this.refreshing = undefined)));
	}

	// opened finds the tests of a file that somebody opens. gopls does not know a
	// package that is new in the disk until then, and it takes a while.
	private async opened(uri: vscode.Uri): Promise<void> {
		if (!isTestFile(uri)) {
			return;
		}
		const id = uri.toString();
		for (const ms of [0, 500, 2000, 5000]) {
			await new Promise((resolve) => setTimeout(resolve, ms));
			if (this.disposed) {
				return;
			}
			await this.refresh();
			const tests = this.packages.get(idOf(path.dirname(uri.fsPath)))?.tests.values() ?? [];
			if ([...tests].some((item) => item.uri?.toString() === id)) {
				return;
			}
		}
	}

	private async find(): Promise<void> {
		while (this.stale) {
			this.stale = false;
			const folders = (vscode.workspace.workspaceFolders ?? []).filter((f) => f.uri.scheme === 'file');
			const arg = { Files: folders.map((f) => f.uri.toString()), Recursive: true, Mode: 1 /* with their tests */ };
			// If the server stopped, or the workspace has errors, the ones there were stay.
			const result = await this.tools.command('gopls.packages', arg).catch(() => undefined);
			if (result && !this.disposed) {
				this.update(result as PackagesResult);
			}
		}
	}

	// update changes the items for what gopls found. Those that are still there
	// keep what happened to them.
	private update(result: PackagesResult): void {
		const found = new Map<string, Directory>();
		for (const p of result.Packages ?? []) {
			for (const file of p.TestFiles ?? []) {
				const uri = vscode.Uri.parse(file.URI), dir = path.dirname(uri.fsPath);
				if (!fs.existsSync(uri.fsPath)) {
					continue; // gopls keeps the directories that went away for a while
				}
				const importPath = p.ForTest || p.Path;
				let pkg = found.get(idOf(dir));
				if (!pkg) {
					const root = p.ModulePath ? moduleRoot(dir) : undefined;
					found.set(idOf(dir), (pkg = { path: importPath, dir, module: root ? p.ModulePath : importPath, root: root ?? dir, tests: new Map() }));
				}
				for (const { Name, Loc } of file.Tests ?? []) {
					const { start, end } = Loc.range;
					pkg.tests.set(Name, { uri, range: new vscode.Range(start.line, start.character, end.line, end.character) });
				}
			}
		}
		this.keepUnfinished(found);
		for (const id of this.packages.keys()) {
			if (!found.has(id)) {
				this.packages.delete(id);
			}
		}
		for (const [id, { tests, ...dir }] of found) {
			const old = this.packages.get(id);
			const item = old?.path === dir.path ? old.item : this.controller.createTestItem(id, dir.path, vscode.Uri.file(dir.dir));
			const pkg: Package = { ...dir, item, tests: new Map() };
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
			this.packages.set(id, pkg);
		}
		this.controller.items.replace([...this.packages.values()].map((p) => p.item));
		this.changed.fire();
	}

	// keepUnfinished adds to found the tests that open documents still have.
	// While somebody writes a statement, gopls does not see what is after it.
	private keepUnfinished(found: Map<string, Directory>): void {
		for (const document of vscode.workspace.textDocuments) {
			const id = idOf(path.dirname(document.uri.fsPath)), uri = document.uri.toString();
			const old = isTestFile(document.uri) && fs.existsSync(document.uri.fsPath) ? this.packages.get(id) : undefined;
			for (const [name, { range, uri: file }] of old?.tests ?? []) {
				if (!old || !range || name.includes('/') || file?.toString() !== uri || found.get(id)?.tests.has(name)) {
					continue;
				}
				const declaration = new RegExp(`^func ${name}\\((\\w+ \\*testing\\.[TBF])?\\)`, 'm').exec(document.getText());
				if (!declaration) {
					continue;
				}
				let pkg = found.get(id);
				if (!pkg) {
					found.set(id, (pkg = { path: old.path, dir: old.dir, module: old.module, root: old.root, tests: new Map() }));
				}
				const lines = document.positionAt(declaration.index).line - range.start.line; // that it has moved
				for (const [test, { range }] of old.tests) {
					if (range && includes([name], test)) {
						pkg.tests.set(test, { uri: document.uri, range: new vscode.Range(range.start.translate(lines), range.end.translate(lines)) });
					}
				}
			}
		}
	}

	// place returns the id of a test of pkg, the item where it goes, which is that
	// of the test that it is in or that of the package, and its name in it.
	private place(pkg: Package, name: string): { id: string; parent: vscode.TestItem; label: string } {
		const id = `${pkg.item.id} ${name}`;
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
		for (const [id, pkg] of this.packages) {
			const tests = [...pkg.tests].filter(([, item]) => item.range && item.uri?.toString() === uri);
			if (tests.length === 0) {
				continue;
			}
			const add = (range: vscode.Range, title: string, ...args: [names?: string[], kind?: Kind]): void => {
				lenses.push(new vscode.CodeLens(range, { title, command: 'goty.test', arguments: [id, ...args] }));
			};
			const clause = document.positionAt(Math.max(0, document.getText().search(/^package\b/m)));
			add(new vscode.Range(clause, clause), 'run package tests');
			const names = tests.map(([name]) => name).filter((name) => !name.includes('/'));
			const inFile = names.filter((name) => !isBenchmark(name)), benchmarks = names.filter(isBenchmark);
			if (inFile.length > 0) {
				add(new vscode.Range(clause, clause), 'run file tests', inFile);
			}
			if (benchmarks.length > 0) {
				add(new vscode.Range(clause, clause), 'run file benchmarks', benchmarks);
			}
			for (const [name, item] of tests) {
				const what = isBenchmark(name) ? 'benchmark' : 'test';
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
			const name = nameOf(item), s: Selection = list.get(pkg) ?? { pkg, tests: [], benchmarks: [], skip: [] };
			list.set(pkg, s);
			if (name === undefined) {
				s.tests = undefined;
			} else if (isBenchmark(name)) {
				s.benchmarks.push(name);
			} else {
				s.tests?.push(name);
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
		this.running.add(cancel);
		const listeners = [token, run.token].map((t) => t?.onCancellationRequested(() => cancel.cancel()));
		const results: Results = {};
		try {
			const selections = this.select(request);
			selections.forEach((s) => this.forget(s));
			const reports = selections.map((s) => new Report(run, s, results, (name) => this.subtest(s.pkg, name)));
			if (kind === 'debug') {
				for (const r of reports) {
					if (!cancel.token.isCancellationRequested) {
						await debug(goty, run, r, cancel.token);
					}
					r.end(cancel.token.isCancellationRequested);
				}
				return results;
			}
			// Whole packages of a module go together, so that they build and run at once.
			const groups = new Map<string, Report[]>();
			for (const r of reports) {
				const { pkg, tests, benchmarks, skip } = r.selection;
				const key = tests || benchmarks.length > 0 || skip.length > 0 ? pkg.item.id : pkg.root;
				groups.set(key, [...(groups.get(key) ?? []), r]);
			}
			const files = new Map<string, Map<string, Block>>(); // by path
			for (const group of groups.values()) {
				const blocksOf = (name: string): Map<string, Block> => {
					const file = this.fileOf(name, group[0].selection.pkg);
					const blocks = files.get(file ?? '') ?? new Map<string, Block>();
					if (file) {
						files.set(file, blocks);
					}
					return blocks;
				};
				await goTest(goty, run, group, cancel.token, kind === 'coverage' ? blocksOf : undefined);
			}
			for (const [file, blocks] of files) {
				const list = [...blocks.values()];
				const count = (bs: Block[]): number => bs.reduce((n, b) => n + b.statements, 0);
				const coverage = new vscode.FileCoverage(vscode.Uri.file(file), new vscode.TestCoverageCount(count(list.filter((b) => b.count > 0)), count(list)));
				this.blocks.set(coverage, list);
				run.addCoverage(coverage);
			}
			return results;
		} finally {
			this.running.delete(cancel);
			listeners.forEach((l) => l?.dispose());
			run.end();
		}
	}

	// forget removes the subtests that only a run found, if they are going to run
	// again: they can have other names now.
	private forget(s: Selection): void {
		for (const [name, item] of s.pkg.tests) {
			const named = s.tests?.includes(name) || s.benchmarks.includes(name);
			if (!item.range && !named && runs(s, name)) {
				item.parent?.children.delete(item.id);
				s.pkg.tests.delete(name);
			}
		}
	}

	// details returns the statements of a file that a run added the coverage of.
	details(file: vscode.FileCoverage): Promise<vscode.StatementCoverage[]> {
		return statements(file.uri, this.blocks.get(file) ?? []);
	}

	// subtest adds the item of a subtest that gopls did not find, as its name is not
	// a constant.
	private subtest(of: Package, name: string): vscode.TestItem | undefined {
		const pkg = this.packages.get(of.item.id) ?? of; // there can be a newer one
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

	// fileOf returns the path of a file that the coverage profile of pkg names by
	// its import path. It can be of a package without tests.
	private fileOf(name: string, pkg: Package): string | undefined {
		let module = '', root = '';
		for (const p of [pkg, ...this.packages.values()]) {
			if (name.startsWith(`${p.module}/`) && p.module.length > module.length) {
				({ module, root } = p);
			}
		}
		return module ? path.join(root, name.slice(module.length)) : undefined;
	}
}

// moduleRoot returns the directory of the go.mod for the packages in dir.
function moduleRoot(dir: string): string | undefined {
	for (let d = dir; ; d = path.dirname(d)) {
		if (fs.existsSync(path.join(d, 'go.mod'))) {
			return d;
		}
		if (path.dirname(d) === d) {
			return undefined;
		}
	}
}

// runs reports whether a test, or a benchmark, is one of a selection.
function runs(s: Selection, name: string): boolean {
	return (isBenchmark(name) ? includes(s.benchmarks, name) : !s.tests || includes(s.tests, name)) && !includes(s.skip, name);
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
	private readonly active = new Set<string>(); // those that have not stopped
	private readonly failed = new Map<string, Failure[]>(); // also those around the ones to run
	private readonly output = new Map<string, TestEvent[]>(); // by test; that of the package is in ""
	private crash: string | undefined; // what the program printed when it died

	constructor(
		private readonly run: vscode.TestRun,
		readonly selection: Selection,
		private readonly results: Results,
		private readonly subtest: (name: string) => vscode.TestItem | undefined,
	) {
		const { pkg, tests, benchmarks } = selection;
		for (const [name, item] of pkg.tests) {
			if (runs(selection, name) && (item.range || tests?.includes(name) || benchmarks.includes(name))) {
				this.waiting.set(name, item);
				run.enqueued(item);
			}
		}
	}

	// itemOf returns the item of a test that runs. The test around one that runs
	// alone runs too, and only for that: it has none.
	private itemOf(name: string): vscode.TestItem | undefined {
		return name && runs(this.selection, name) ? (this.selection.pkg.tests.get(name) ?? this.subtest(name)) : undefined;
	}

	// nameOf returns the name of the test of an event. When a benchmark ends, it has
	// the number of CPUs after its name.
	private nameOf(e: TestEvent): string {
		const name = e.Test ?? '';
		if (isBenchmark(name) && e.Action !== 'run' && !this.started.has(name)) {
			const without = name.replace(/-\d+$/, '');
			return this.started.has(without) ? without : name;
		}
		return name;
	}

	// event tells VS Code of an event. build returns the output of a build that
	// failed.
	event(e: TestEvent, build?: (importPath: string) => string | undefined): void {
		const name = this.nameOf(e);
		const item = this.itemOf(name);
		if (e.Output !== undefined) {
			const list = this.output.get(name) ?? [];
			list.push(e);
			this.output.set(name, list);
			if (e.OutputType !== 'frame' && (this.crash !== undefined || isCrash(e.Output))) {
				this.crash = (this.crash ?? '') + e.Output;
			}
			print(this.run, e.Output, item);
		}
		if (!name) {
			if (e.Action === 'pass' || e.Action === 'skip') {
				this.end();
			} else if (e.Action === 'fail') {
				const text = e.FailedBuild === undefined ? undefined : build?.(e.FailedBuild);
				if (text === undefined) {
					this.fail();
				} else {
					this.error(buildFailure(text));
				}
			}
			return;
		}
		const ms = e.Elapsed === undefined ? undefined : e.Elapsed * 1000;
		switch (e.Action) {
			case 'run':
				if (isBenchmark(name)) { // one at a time, and nothing says that the others ended
					[...this.active].filter((n) => !includes([n], name)).forEach((n) => this.active.delete(n));
				}
				this.started.add(name);
				this.active.add(name);
				if (item) {
					this.run.started(item);
				}
				break;
			case 'pause':
				this.active.delete(name);
				break;
			case 'cont':
				this.active.add(name);
				break;
			case 'pass':
			case 'bench':
				this.result(name, 'passed', ms);
				break;
			case 'skip':
				this.result(name, 'skipped');
				break;
			case 'fail':
				this.result(name, 'failed', ms, this.why(name, [...this.failed.keys()]));
		}
	}

	private result(name: string, result: 'passed' | 'skipped' | 'failed', ms?: number, why: Failure[] = []): void {
		this.active.delete(name);
		this.waiting.delete(name);
		if (result === 'failed') {
			this.failed.set(name, why);
		}
		const item = this.itemOf(name);
		if (!item) {
			return;
		}
		this.results[item.id] = result;
		if (result === 'failed') {
			this.run.failed(item, why.map((f) => this.message(f, item)), ms);
		} else if (result === 'passed') {
			this.run.passed(item, ms);
		} else {
			this.run.skipped(item);
		}
	}

	// why returns the messages of a test that failed, or of the program that died with
	// it. If one in it failed too, that one has them.
	private why(name: string, failed: string[], text = ''): Failure[] {
		const own = failures(this.output.get(name) ?? []), last = this.crash?.trim() || text;
		return own.length > 0 || !last || failed.some((n) => n !== name && includes([name], n)) ? own : [{ text: last }];
	}

	// fail gives their results to the tests that have none when those of the package
	// fail and it is not for the build.
	private fail(): void {
		const output = (this.output.get('') ?? []).map((e) => e.Output ?? '');
		const text = output.join('').trim() || 'the tests did not end';
		if (!output.some((line) => /^(PASS|FAIL)\r?\n?$/.test(line))) {
			// The program died, for example with a log.Fatal or for the time that it
			// took, and the tests that were running did not fail before.
			const list = [...this.active];
			list.map((name) => [name, this.why(name, list, text)] as const).forEach(([name, why]) => this.result(name, 'failed', undefined, why));
		}
		if (this.failed.size === 0 && this.started.size === 0 && this.waiting.size > 0) {
			this.error({ text });
		} else if (this.failed.size === 0) {
			// All of them passed, but a TestMain did not, for example.
			const { item } = this.selection.pkg;
			this.results[item.id] = 'errored';
			this.run.errored(item, this.message({ text }, item));
		}
		this.end();
	}

	// error says that the tests without a result could not run.
	error(f: Failure): void {
		for (const [, item] of this.waiting) {
			this.results[item.id] = 'errored';
			this.run.errored(item, this.message(f, item));
		}
		this.waiting.clear();
	}

	// end gives a result to the tests that have none. There is no event for the end
	// of a benchmark. The other ones did not run: an example without an output, or a
	// subtest if the test that it is in failed before it.
	end(cancelled = false): void {
		for (const [name] of [...this.waiting]) {
			const around = cancelled ? undefined : [...this.failed.keys()].find((n) => includes([n], name) && !runs(this.selection, n));
			if (around !== undefined) {
				this.result(name, 'failed', undefined, this.failed.get(around));
			} else {
				this.result(name, !cancelled && this.started.has(name) && isBenchmark(name) ? 'passed' : 'skipped');
			}
		}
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

// goTest runs goty test for packages of the same module. With blocksOf, it adds
// their coverage to what it returns for each file.
async function goTest(goty: string, run: vscode.TestRun, reports: Report[], token: vscode.CancellationToken, blocksOf?: (name: string) => Map<string, Block>): Promise<void> {
	const { pkg, tests, benchmarks, skip } = reports[0].selection;
	const { flags, args: own, timeout, env } = settings(pkg);
	const args = ['test', '-json', '-fullpath'];
	if (timeout && benchmarks.length === 0) {
		args.push(`-timeout=${timeout}`); // as vscode-go: the benchmarks take what they need
	}
	args.push(...flags, ...selection(tests, benchmarks), ...skipping(skip));
	const dir = blocksOf && (await fs.promises.mkdtemp(path.join(os.tmpdir(), 'goty-cover-')));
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
		if (token.isCancellationRequested && !e.Test && e.Output === undefined) {
			return; // it fails because somebody ends it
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
		if (profile && blocksOf) {
			parseProfile(await fs.promises.readFile(profile, 'utf8').catch(() => ''), blocksOf);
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
// output. When token is cancelled, it ends the command and those that it ran. With
// input, the command reads what others write to the stream that input gets.
function spawn(
	command: string,
	args: string[],
	options: cp.SpawnOptions,
	token: vscode.CancellationToken | undefined,
	line: (s: string) => void,
	stderr: (s: string) => void,
	input?: (w: Writable) => void,
): Promise<void> {
	return new Promise((resolve, reject) => {
		// On Unix it has a group of its own, with the program of the tests.
		const p = cp.spawn(command, args, { ...options, detached: process.platform !== 'win32', stdio: ['pipe', 'pipe', 'pipe'] });
		p.stdin!.on('error', () => {}); // it ended without reading all
		if (input) {
			input(p.stdin!);
		} else {
			p.stdin!.end();
		}
		let timer: NodeJS.Timeout | undefined;
		const signal = (name: NodeJS.Signals): void => {
			try {
				process.kill(-p.pid!, name);
			} catch {
				// it has ended
			}
		};
		const cancel = token?.onCancellationRequested(() => {
			if (p.pid === undefined) {
				return;
			}
			if (process.platform === 'win32') {
				cp.spawn('taskkill', ['/pid', String(p.pid), '/T', '/F']).on('error', () => p.kill());
				return;
			}
			signal('SIGINT'); // so that go removes its temporary files
			timer = setTimeout(() => signal('SIGKILL'), 5000);
		});
		const close = (): void => {
			clearTimeout(timer);
			cancel?.dispose();
		};
		let rest = '';
		p.stdout!.setEncoding('utf8').on('data', (text: string) => {
			const lines = (rest + text).split('\n');
			rest = lines.pop()!;
			lines.forEach(line);
		});
		p.stderr!.setEncoding('utf8').on('data', stderr);
		p.on('error', (err) => {
			close();
			reject(err);
		});
		p.on('close', () => {
			close();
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
async function debug(goty: string, run: vscode.TestRun, report: Report, token: vscode.CancellationToken): Promise<void> {
	if (!vscode.extensions.getExtension('golang.go')) {
		const message = 'To debug, Goty needs the Go extension (golang.go), whose debugger is Delve.';
		void vscode.window.showErrorMessage(`Goty: ${message}`);
		report.error({ text: message });
		return;
	}
	const { pkg, tests, benchmarks, skip } = report.selection;
	const { flags, args, env } = settings(pkg);
	const id = `${Date.now()} ${pkg.item.id}`;
	let output = '', launched = false, problem: string | undefined;
	let session: vscode.DebugSession | undefined;
	let ended = (): void => {};
	const end = new Promise<void>((resolve) => (ended = resolve));
	const isOurs = (s: vscode.DebugSession): boolean => s.configuration.gotyTests === id;
	const stop = (): void => {
		if (session) { // without one, this would stop those of others
			void vscode.debug.stopDebugging(session);
		}
	};

	// go test -json runs the tests with -test.v=test2json, and this command, which is
	// part of go, makes the events of what they print.
	let events: Writable | undefined;
	const reading = spawn(
		goty,
		['tool', 'test2json', '-p', pkg.path, '-t'],
		{ cwd: pkg.root, env },
		undefined,
		(line) => {
			const e = parseEvent(line);
			if (e.Test || e.Output !== undefined) { // the program can fail after the last PASS
				report.event(e);
			}
		},
		(text) => print(run, text),
		(w) => (events = w),
	);
	reading.catch(() => {}); // it is for later

	const listeners = [
		vscode.debug.registerDebugAdapterTrackerFactory('go', {
			createDebugAdapterTracker: (s) => {
				if (!isOurs(s)) {
					return undefined;
				}
				return {
					onDidSendMessage: (m) => {
						if (m.type === 'event' && m.event === 'output' && typeof m.body?.output === 'string') {
							output += m.body.output;
							if (launched && m.body.category !== 'console') { // what Delve says is not of the program
								events?.write(m.body.output);
							}
							m.body.output = m.body.output.replace(/[\x0e\x0f\x16]/g, ''); // the marks of test2json
						} else if (m.type === 'response' && m.command === 'initialize') {
							session = s; // it cannot stop before this
							if (token.isCancellationRequested) {
								stop();
							}
						} else if (m.type === 'event' && m.event === 'initialized') {
							launched = true; // it is built
						} else if (m.type === 'response' && m.command === 'launch' && m.success === false) {
							problem = String(m.body?.error?.format ?? m.message);
						}
					},
				};
			},
		}),
		vscode.debug.onDidTerminateDebugSession((s) => {
			if (isOurs(s)) {
				ended();
			}
		}),
		token.onCancellationRequested(stop),
	];
	try {
		const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(pkg.dir));
		const config: vscode.DebugConfiguration = {
			type: 'go',
			request: 'launch',
			name: `Debug ${[...(tests ?? [pkg.path]), ...benchmarks].join(', ')}`,
			mode: 'test',
			program: pkg.dir,
			args: ['-test.v=test2json', '-test.fullpath', ...selection(tests, benchmarks, 'test.'), ...skipping(skip, 'test.'), ...args],
			env: Object.fromEntries(Object.entries(env).filter(([name, value]) => process.env[name] !== value)),
			gotyTests: id,
			buildFlags: flags.join(' '),
		};
		if (await vscode.debug.startDebugging(folder, config, { testRun: run })) {
			await end;
		} else {
			problem ??= 'the debugger did not start';
		}
		events?.end();
		await reading;
		// Delve says how the program ended, if nobody stopped it before.
		const status = /^Process \d+ has exited with status (-?\d+)/m.exec(output)?.[1];
		if (token.isCancellationRequested) {
			return;
		}
		if (problem !== undefined) {
			const failure = buildFailure(output);
			report.error({ ...failure, text: failure.line === undefined ? `${problem}\n${output}`.trim() : failure.text });
		} else if (status !== undefined) {
			report.event({ Action: status === '0' ? 'pass' : 'fail' });
		}
	} catch (err) {
		if (!token.isCancellationRequested) {
			report.error({ text: String(err) });
		}
	} finally {
		events?.end();
		listeners.forEach((l) => l.dispose());
	}
}
