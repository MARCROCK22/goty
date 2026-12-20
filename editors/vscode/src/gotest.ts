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

const isBenchmark = (name: string): boolean => name.startsWith('Benchmark');

// selection returns the flags for a run of only the tests and benchmarks with
// these names, such as TestPort or TestPort/zero. In a program of tests, the
// flags begin with "test.".
export function selection(names: string[], prefix = ''): string[] {
	const tests = names.filter((name) => !isBenchmark(name)), benchmarks = names.filter(isBenchmark);
	const flags = [`-${prefix}run=${tests.length > 0 ? pattern(tests) : '^$'}`];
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

// A TextEvents makes the events of the output of a program of tests with
// -test.v, as that of the debugger, which has no JSON.
export class TextEvents {
	private test: string | undefined;

	constructor(private readonly pkg: string) {}

	parse(line: string): TestEvent[] {
		const output: TestEvent = { Action: 'output', Package: this.pkg, Test: this.test, Output: `${line}\n` };
		let m = /^=== (RUN|CONT|NAME|PAUSE) +(\S+)$/.exec(line);
		if (m) {
			this.test = output.Test = m[1] === 'PAUSE' ? undefined : m[2];
			output.OutputType = 'frame';
			return m[1] === 'RUN' ? [{ ...output, Action: 'run', Output: undefined, OutputType: undefined }, output] : [output];
		}
		m = /^ *--- (PASS|FAIL|SKIP): (\S+) \((\d+\.\d+)s\)$/.exec(line);
		if (m) {
			output.Test = m[2];
			output.OutputType = 'frame';
			return [output, { Action: m[1].toLowerCase(), Package: this.pkg, Test: m[2], Elapsed: Number(m[3]) }];
		}
		if (/^(PASS|FAIL)$/.test(line)) {
			this.test = undefined;
			return [{ ...output, Test: undefined }, { Action: line.toLowerCase(), Package: this.pkg }];
		}
		if (this.test && /^ +\S+\.\w+:\d+: /.test(line)) {
			output.OutputType = 'error'; // or a log: there is no difference
		}
		return [output];
	}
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
	if (list.length > 0) {
		return list;
	}
	// A panic, for example.
	const text = events.filter((e) => e.OutputType !== 'frame').map((e) => e.Output ?? '').join('').trim();
	return text ? [{ text }] : [];
}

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

// parseProfile adds to files the blocks of a coverage profile. The names of the
// files have the import path of their package. A block can be in the profile
// several times, one for each package that was tested.
export function parseProfile(profile: string, files: Map<string, Map<string, Block>>): void {
	for (const line of profile.split('\n')) {
		const m = /^(.+):(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)\r?$/.exec(line);
		if (!m) {
			continue; // the mode
		}
		const [startLine, startColumn, endLine, endColumn, statements, count] = m.slice(2).map(Number);
		let blocks = files.get(m[1]);
		if (!blocks) {
			files.set(m[1], (blocks = new Map()));
		}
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
