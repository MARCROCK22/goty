// This file knows what goty test takes and prints, and nothing of VS Code. goty
// test is go test for a package with .gty files.

// A TestEvent is a line of the output of go test -json: see go doc test2json.
export interface TestEvent {
	Action: string;
	Package?: string;
	Test?: string;
	Elapsed?: number; // seconds
	Output?: string;
	OutputType?: string; // what Output is, if it is not what the test prints
	ImportPath?: string; // for the output of a build
	FailedBuild?: string; // the ImportPath of the build that failed
}

function pattern(names: string[]): string {
	const element = (s: string): string => `^${s.replace(/[\\.+*?()|[\]{}^$]/g, '\\$&')}$`;
	return names.map((name) => name.split('/').map(element).join('/')).join('|');
}

export const isBenchmark = (name: string): boolean => name.startsWith('Benchmark');

// selection returns the flags for a run of the tests with these names, such as
// TestPort or TestPort/zero, or of all of them if tests is undefined, and of these
// benchmarks. In a program of tests, the flags begin with "test.".
export function selection(tests: string[] | undefined, benchmarks: string[], prefix = ''): string[] {
	const flags: string[] = [];
	if (tests) {
		flags.push(`-${prefix}run=${tests.length > 0 ? pattern(tests) : '^$'}`);
	}
	if (benchmarks.length > 0) {
		flags.push(`-${prefix}bench=${pattern(benchmarks)}`);
	}
	return flags;
}

// skipping returns the flags for a run without the tests with these names.
export function skipping(names: string[], prefix = ''): string[] {
	return names.length > 0 ? [`-${prefix}skip=${pattern(names)}`] : [];
}

// includes reports whether name is one of names, or a subtest of one.
export function includes(names: string[], name: string): boolean {
	return names.some((n) => name === n || name.startsWith(`${n}/`));
}

// parseEvent returns the event in a line of the output of go test -json. What
// is not an event is something that a test printed in another way.
export function parseEvent(line: string): TestEvent {
	if (line.startsWith('{')) {
		try {
			const e = JSON.parse(line) as TestEvent;
			if (typeof e.Action === 'string') {
				return e;
			}
		} catch {
			// it only seems one
		}
	}
	return { Action: 'output', Output: `${line}\n` };
}

// A Failure is a message of a test, and the place in the code that it begins
// with, if it does.
export interface Failure {
	file?: string; // without its directory, or relative to that of the command
	line?: number; // from 1
	text: string;
}

// failures returns why a test fails, from its output events.
export function failures(events: TestEvent[]): Failure[] {
	const list: Failure[] = [];
	for (const e of events) {
		const text = e.Output ?? '';
		if (e.OutputType === 'error') {
			const m = /^\s*(.+?\.\w+):(\d+): ?([^]*)$/.exec(text);
			list.push(m ? { file: m[1], line: Number(m[2]), text: m[3] } : { text: text.trimStart() });
		} else if (e.OutputType === 'error-continue' && list.length > 0) {
			list[list.length - 1].text += text.replace(/^ {1,8}/, '');
		}
	}
	for (const f of list) {
		f.text = f.text.trimEnd();
	}
	// A panic has no mark: it can come after an error. A benchmark prints its name.
	const rest = events.filter((e) => e.OutputType !== 'frame').map((e) => e.Output ?? '').filter((line) => !/^Benchmark\S*\s*$/.test(line));
	const text = rest.slice(list.length > 0 ? rest.findIndex(isCrash) : 0).join('').trim();
	if (text && (list.length === 0 || rest.some(isCrash))) {
		list.push({ text });
	}
	return list;
}

// isCrash reports whether a line of output is the first one of what a program
// prints when it dies.
export const isCrash = (line: string): boolean => /^(panic|fatal error): /.test(line);

// buildFailure returns why a package does not build, from the output of the
// build: its place is that of the first error.
export function buildFailure(output: string): Failure {
	const m = /^(.+?\.\w+):(\d+)(?::\d+)?: /m.exec(output);
	return { text: output.trim(), file: m?.[1], line: m ? Number(m[2]) : undefined };
}

// A Block is a part of a file in a coverage profile. The columns are in bytes,
// and everything counts from 1.
export interface Block {
	startLine: number;
	startColumn: number;
	endLine: number;
	endColumn: number;
	statements: number;
	count: number;
}

// parseProfile adds the blocks of a coverage profile to the ones of each file,
// which blocksOf returns for its name: that of the file in its package, as
// example.com/m/p/name.gty. A block can be in the profile several times, one for
// each package that was tested.
export function parseProfile(profile: string, blocksOf: (name: string) => Map<string, Block>): void {
	for (const line of profile.split('\n')) {
		const m = /^(.+):(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)\r?$/.exec(line);
		if (!m) {
			continue; // the mode
		}
		const [startLine, startColumn, endLine, endColumn, statements, count] = m.slice(2).map(Number);
		const blocks = blocksOf(m[1]);
		const key = `${startLine}.${startColumn},${endLine}.${endColumn}`;
		const block = blocks.get(key);
		if (block) {
			block.count += count;
		} else {
			blocks.set(key, { startLine, startColumn, endLine, endColumn, statements, count });
		}
	}
}

// parseEnv returns the variables in the text of a file with a NAME=value in each
// line, as that of vscode-go's setting go.testEnvFile.
export function parseEnv(text: string): { [name: string]: string } {
	const env: { [name: string]: string } = {};
	for (const line of text.split(/\r?\n/)) {
		const m = /^\s*(?:export\s+)?([\w.-]+)\s*=\s*(.*?)\s*$/.exec(line);
		if (m) {
			env[m[1]] = m[2].replace(/^(["'])(.*)\1$/, '$2');
		}
	}
	return env;
}
