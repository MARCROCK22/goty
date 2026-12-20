import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';

// findTool returns the path of the program name: setting when it is set;
// otherwise the first name found on PATH, in GOBIN, in each GOPATH's bin or in
// ~/go/bin, where go install puts it. VS Code started from a desktop menu
// often lacks GOPATH/bin on its PATH.
export function findTool(name: string, setting: string | undefined, env: NodeJS.ProcessEnv = process.env): string | undefined {
	if (setting) {
		return setting.startsWith('~/') ? path.join(os.homedir(), setting.slice(2)) : setting;
	}
	return (
		inPath(name, env) ??
		search(name, [...(env.GOPATH ?? '').split(path.delimiter).map((p) => (p ? path.join(p, 'bin') : '')), path.join(os.homedir(), 'go', 'bin')])
	);
}

// inPath returns the path of the program name if it is on PATH or in GOBIN.
export function inPath(name: string, env: NodeJS.ProcessEnv = process.env): string | undefined {
	return search(name, [...(env.PATH ?? '').split(path.delimiter), env.GOBIN]);
}

function search(name: string, dirs: (string | undefined)[]): string | undefined {
	const exe = process.platform === 'win32' ? `${name}.exe` : name;
	for (const dir of dirs) {
		if (!dir || !path.isAbsolute(dir)) {
			continue;
		}
		const file = path.join(dir, exe);
		if (isExecutable(file)) {
			return file;
		}
	}
	return undefined;
}

function isExecutable(file: string): boolean {
	try {
		if (!fs.statSync(file).isFile()) {
			return false;
		}
		if (process.platform !== 'win32') {
			fs.accessSync(file, fs.constants.X_OK);
		}
		return true;
	} catch {
		return false;
	}
}
