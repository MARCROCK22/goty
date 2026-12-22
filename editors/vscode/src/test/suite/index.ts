// index runs the tests inside VS Code's extension host: see runTest.
import * as path from 'path';
import Mocha = require('mocha');

export function run(): Promise<void> {
	const mocha = new Mocha({ ui: 'tdd', color: true, timeout: 5 * 60 * 1000 });
	mocha.addFile(path.join(__dirname, 'extension.test.js'));
	mocha.addFile(path.join(__dirname, 'quotes.test.js'));
	mocha.addFile(path.join(__dirname, 'tests.test.js'));
	if (process.env.GOTY_VSCODE_GO === '1') {
		mocha.addFile(path.join(__dirname, 'debug.test.js'));
	}
	return new Promise((resolve, reject) => {
		mocha.run((failures) => (failures > 0 ? reject(new Error(`${failures} tests failed`)) : resolve()));
	});
}
