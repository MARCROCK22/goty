import * as assert from 'assert';
import * as vscode from 'vscode';
import { file, waitFor } from './util';

// These tests debug test-fixtures/workspace/app with vscode-go's debugger,
// which runs Delve: see runTest.

interface StoppedEvent {
	body: { reason: string; threadId: number };
}

interface StackFrame {
	line: number;
	source?: { path?: string };
}

async function topFrame(session: vscode.DebugSession, threadId: number): Promise<StackFrame> {
	const r = await session.customRequest('stackTrace', { threadId, startFrame: 0, levels: 1 });
	return r.stackFrames[0];
}

suite('debugging', () => {
	test('stops at a breakpoint in a .goty file and steps in it', async () => {
		const add = file('app/add.goty');
		const stops: StoppedEvent[] = [];
		const tracker = vscode.debug.registerDebugAdapterTrackerFactory('go', {
			createDebugAdapterTracker: () => ({
				onDidSendMessage: (m) => {
					if (m.type === 'event' && m.event === 'stopped') {
						stops.push(m);
					}
				},
			}),
		});
		// Line 5 is `s := a + b`.
		const bp = new vscode.SourceBreakpoint(new vscode.Location(add, new vscode.Position(4, 0)));
		vscode.debug.addBreakpoints([bp]);
		try {
			const folder = vscode.workspace.workspaceFolders?.[0];
			const started = await vscode.debug.startDebugging(folder, {
				type: 'go',
				request: 'launch',
				name: 'app',
				mode: 'debug',
				program: '${workspaceFolder}/app',
			});
			assert.ok(started, 'the debug session did not start');
			const session = await waitFor('a debug session', () => vscode.debug.activeDebugSession);

			const first = await waitFor('a stop at the breakpoint', () => stops[0]);
			assert.strictEqual(first.body.reason, 'breakpoint');
			let top = await topFrame(session, first.body.threadId);
			assert.strictEqual(top.source?.path, add.fsPath);
			assert.strictEqual(top.line, 5);

			await session.customRequest('next', { threadId: first.body.threadId });
			const second = await waitFor('a stop after the step', () => stops[1]);
			top = await topFrame(session, second.body.threadId);
			assert.strictEqual(top.source?.path, add.fsPath);
			assert.strictEqual(top.line, 6);

			await vscode.debug.stopDebugging(session);
		} finally {
			vscode.debug.removeBreakpoints([bp]);
			tracker.dispose();
		}
	});
});
