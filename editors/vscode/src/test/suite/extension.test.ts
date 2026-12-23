import * as assert from 'assert';
import * as fs from 'fs';
import * as path from 'path';
import * as vscode from 'vscode';
import { file, waitFor } from './util';

// scopes returns a function that says what each word of a file is, the first time that
// it comes after a text. The tokens do not say where the lines end.
async function scopes(name: string): Promise<(after: string, word: string) => string> {
	const tokens = await vscode.commands.executeCommand<{ c: string; t: string }[]>(
		'_workbench.captureSyntaxTokens',
		file(name),
	);
	return (after, word) => {
		let text = '';
		for (const { c, t } of tokens) {
			if (text.includes(after.replace(/\s/g, '')) && c.trim() === word) {
				return t.split(' ').at(-1) ?? '';
			}
			text += c.replace(/\s/g, '');
		}
		return '';
	};
}

suite('goty', () => {
	suiteSetup(async () => {
		const ext = vscode.extensions.getExtension('goty.goty');
		assert.ok(ext, 'the goty extension is not installed');
		await ext.activate();
	});

	test('.gty and .goty files are in the goty language', async () => {
		for (const name of ['lib.gty', 'farewell.goty']) {
			const doc = await vscode.workspace.openTextDocument(file(name));
			assert.strictEqual(doc.languageId, 'goty', name);
		}
	});

	test('the syntax of goty has its colors', async () => {
		const scope = await scopes('colors.gty');
		for (const [after, word, want] of [
			['enum', 'event', 'entity.name.type.gty'],
			['event', 'int', 'storage.type.numeric.go'],
			['key = (', 'u', 'variable.parameter.go'],
			['key = (u ', 'user', 'entity.name.type.go'],
			['key = (u user)', 'string', 'storage.type.string.go'],
			['key = (u user)', '=>', 'keyword.operator.arrow.gty'],
			['pair = (a, b ', 'user', 'entity.name.type.go'],
			['pair = (a, b user) (', 'x', 'variable.parameter.go'],
			['pair = (a, b user) (x int, err ', 'error', 'storage.type.error.go'],
			['return ', 'match', 'keyword.control.match.gty'],
			['match f { figure.Point(at ', 'user', 'entity.name.type.go'],
			['=> at, (', 'other', 'variable.parameter.go'],
			['=> at, (other ', 'figure', 'entity.name.type.go'],
			['match m { move.Step(figure.Point(', 'by', 'variable.parameter.go'],
			['match m { move.Step(figure.Point(by ', 'user', 'entity.name.type.go'],
			['=> by, move.Step(figure.', 'Blank', 'variable.other.go'],
			['=> by, move.Step(figure.Blank, ', 'n', 'variable.parameter.go'],
			['=> by, move.Step(figure.Blank, n ', 'int', 'storage.type.numeric.go'],
			['return match (a, b, n) { (figure.Point(', 'at', 'variable.parameter.go'],
			['return match (a, b, n) { (figure.Point(at ', 'user', 'entity.name.type.go'],
			['return match (a, b, n) { (figure.Point(at user), figure.', 'Blank', 'variable.other.go'],
			['(figure.Point(at user), figure.Blank, 1) ', '=>', 'keyword.operator.arrow.gty'],
			['=> at, (_, ', 'g', 'variable.parameter.go'],
			['=> at, (_, g ', 'figure', 'entity.name.type.go'],
			['=> at, (_, g figure, ', 'count', 'variable.parameter.go'],
			['=> at, (_, g figure, count ', 'int', 'storage.type.numeric.go'],
			['=> color(g), (', 'f', 'variable.parameter.go'],
			['=> color(g), (f ', 'figure', 'entity.name.type.go'],
			['plain := ', '{n}', 'string.quoted.double.go'],
			['plain := "{n} " + ', '$"', 'punctuation.definition.string.begin.gty'],
			['plain := "{n} " + $"', '{{', 'constant.character.escape.gty'],
			['plain := "{n} " + $"{{n', '}}', 'constant.character.escape.gty'],
			['{{n}} ', '{', 'punctuation.definition.template-expression.begin.gty'],
			['{{n}} {', 'name', 'variable.other.go'],
			['{{n}} {u.name', ':q', 'constant.other.placeholder.gty'],
			['{{n}} {u.name:q', '}', 'punctuation.definition.template-expression.end.gty'],
			['{{n}} {u.name:q}, {n + ', '1', 'constant.numeric.decimal.go'],
			['{{n}} {u.name:q}, {n + 1:03d}', 'of 100%', 'string.quoted.double.gty'],
			['{{n}} {u.name:q}, {n + 1:03d} of 100%', '"', 'punctuation.definition.string.end.gty'],
			['return plain + $"{', 'if', 'keyword.control.go'],
			['return plain + $"{if n > 1 { $"', 'in', 'string.quoted.double.gty'],
			['return plain + $"{if n > 1 { $"in {u.name}', '? match it', 'string.quoted.double.gty'],
			['{ $"in {u.name}? match it" } ', 'else', 'keyword.control.go'],
			['{ $"in {u.name}? match it" } else { "\\n" }}', '=>', 'string.quoted.double.gty'],
			['figure.Point(u), n)).name}" + $`', 'enum', 'string.quoted.raw.gty'],
			['figure.Point(u), n)).name}" + $` enum {n:x}? {', 'match', 'keyword.control.match.gty'],
			['figure.Point(u), n)).name}" + $` enum {n:x}? {match n { 1 ', '=>', 'keyword.operator.arrow.gty'],
			['{match n { 1 => "one", _ => "many" }', ':5s', 'constant.other.placeholder.gty'],
			['return a', '?', 'keyword.operator.try.gty'],
			['return a?.', 'owner', 'variable.other.go'],
			['return a?.owner', '?', 'keyword.operator.try.gty'],
			['return a?.owner?.named?.name ', '??', 'keyword.operator.coalesce.gty'],
			['return a?.owner?.named?.name ?? ', 'names', 'variable.other.go'],
			['?? names["owner"] ?? $"no {', 'find', 'entity.name.function.support.go'],
			['?? names["owner"] ?? $"no {find(a)', '?', 'keyword.operator.try.gty'],
			['?? names["owner"] ?? $"no {find(a)?.named?.name ', '??', 'keyword.operator.coalesce.gty'],
			['fill(a *account) { a.owner ', '??=', 'keyword.operator.coalesce.gty'],
			['fill(a *account) { a.owner ??= ', 'find', 'entity.name.function.support.go'],
			['fill(a *account) { a.owner ??= find(a)', '?', 'keyword.operator.try.gty'],
			['visit(a *account, ', 'max', 'variable.parameter.go'],
			['visit(a *account, max ', 'int', 'storage.type.numeric.go'],
			['visit(a *account, max int = ', 'depth', 'variable.other.go'],
			['visit(a *account, max int = depth, ', 'mark', 'variable.parameter.go'],
			["max int = depth, mark rune = '-', by *user = ", 'nil', 'constant.language.null.go'],
			["max int = depth, mark rune = '-', by *user = nil) ", 'bool', 'storage.type.boolean.go'],
			// The names of arguments have the color of the keys of a literal.
			['range list { visit(a, ', 'mark', 'variable.other.property.go'],
			["range list { visit(a, mark: '+', max: ", 'i', 'variable.other.go'],
			['sortBy(list, ', 'less', 'variable.other.property.go'],
			['sortBy(list, less: (', 'x', 'variable.parameter.go'],
			['sortBy(list, less: (x, y *', 'account', 'entity.name.type.go'],
			['sortBy(list, less: (x, y *account) bool', '=>', 'keyword.operator.arrow.gty'],
			['last(m: move.Step(', 'count', 'variable.other.property.go'],
			['type server struct { Host ', 'string', 'storage.type.string.go'],
			['type server struct { Host string ', '@[', 'punctuation.definition.attribute.begin.gty'],
			['type server struct { Host string @[', 'required', 'entity.other.attribute-name.gty'],
			['type server struct { Host string @[required] ', '//', 'punctuation.definition.comment.go'],
			['Host string @[required] // its name Port, N int ', 'Max', 'variable.other.property.go'],
			['Max int = 1 << ', 'depth', 'variable.other.go'],
			['Max int = 1 << depth `json:"max"', '`', 'punctuation.definition.string.end.go'],
			['Wait map[string]int = ', 'nil', 'constant.language.null.go'],
			['Label string = ', 'label', 'variable.other.go'],
			['Label string = label @[', 'json', 'entity.other.attribute-name.gty'],
			['Label string = label @[json: ', 'label', 'variable.other.go'],
			['Label string = label @[json: label, ', 'flag', 'entity.other.attribute-name.gty'],
			['next *server = nil at struct { x int = ', 'depth', 'variable.other.go'],
			['next *server = nil at struct { x int = depth; ', 'y', 'variable.other.property.go'],
			['next *server = nil at struct { x int = depth; y int @[required] } } ', 'var', 'keyword.var.go'],
			['bool { if m ', 'is', 'keyword.operator.is.gty'],
			['bool { if m is move.Step(figure.Point(', 'by', 'variable.parameter.go'],
			['bool { if m is move.Step(figure.Point(by ', 'user', 'entity.name.type.go'],
			['bool { if m is move.Step(figure.Point(by user), _) ', '&&', 'keyword.operator.logical.go'],
			['return moves[by.name] ', 'is', 'keyword.operator.is.gty'],
			['return f is figure.Blank || m ', 'is', 'keyword.operator.is.gty'],
			['return f is figure.Blank || m is move.Step(', 'of', 'variable.parameter.go'],
			['return f is figure.Blank || m is move.Step(of, count ', 'int', 'storage.type.numeric.go'],
			['return f is figure.Blank || m is move.Step(of, count int) && ', 'count', 'variable.other.go'],
			['// What somebody can do. ', '@[', 'punctuation.definition.attribute.begin.gty'],
			['// What somebody can do. @[', 'flag', 'entity.other.attribute-name.gty'],
			['// What somebody can do. @[flag, ', 'json', 'entity.other.attribute-name.gty'],
			['@[flag, json] ', 'enum', 'keyword.enum.gty'],
			['@[flag, json] enum ', 'right', 'entity.name.type.gty'],
			['Look = 1 << 0 @[', 'json', 'entity.other.attribute-name.gty'],
			['Look = 1 << 0 @[json: "', 'look', 'string.quoted.double.go'],
			['Look = 1 << 0 @[json: "look"] ', '//', 'punctuation.definition.comment.go'],
			['Touch Break @[', 'json', 'entity.other.attribute-name.gty'],
			['Touch Break @[json: `', 'break', 'string.quoted.raw.go'],
			['Touch Break @[json: `break`] } ', '@[', 'punctuation.definition.attribute.begin.gty'],
			['Touch Break @[json: `break`] } @[json] ', 'enum', 'keyword.enum.gty'],
			['Touch Break @[json: `break`] } @[json] enum ', 'place', 'entity.name.type.gty'],
			['enum place { Inside, Outside @[', 'json', 'entity.other.attribute-name.gty'],
			['enum place { Inside, Outside @[json: "out"] } ', 'var', 'keyword.var.go'],
			['Host: path}\n\t', 'errdefer', 'keyword.control.errdefer.gty'],
			['Host: path}\n\terrdefer s.', 'stop', 'entity.name.function.support.go'],
			['errdefer s.stop()\n\t', 'errdefer', 'keyword.control.errdefer.gty'],
			['errdefer s.stop()\n\terrdefer ', 'func', 'keyword.function.go'],
			['if path == "" { ', 'errdefer', 'keyword.control.errdefer.gty'],
			['case "a": ', 'errdefer', 'keyword.control.errdefer.gty'],
			['case "a": errdefer s.stop()\n\t}\n\t', 'errdefer', 'keyword.control.errdefer.gty'],
			['= nil })()\n\t', 'errdefer', 'keyword.control.errdefer.gty'],
			['func roles(', 'n', 'variable.parameter.go'],
			['for "a" ', 'in', 'keyword.operator.in.gty'],
			['for "a" in all && n ', 'in', 'keyword.operator.in.gty'],
			['for "a" in all && n in []', 'int', 'storage.type.numeric.go'],
			['for "a" in all && n in []int{1, 2, ', 'n', 'variable.other.go'],
			['|| all[0] in []', 'string', 'storage.type.string.go'],
			['if !(n ', 'in', 'keyword.operator.in.gty'],
			['if !(n in seen) && n ', 'in', 'keyword.operator.in.gty'],
			['|| all[0] ', 'in', 'keyword.operator.in.gty'],
			['ok := n ', 'in', 'keyword.operator.in.gty'],
			['ok = n ', 'in', 'keyword.operator.in.gty'],
			['ok = n in(seen) && ', 'match', 'keyword.control.match.gty'],
			['if list ', 'is', 'keyword.operator.is.gty'],
			['if list is [figure.', 'Blank', 'variable.other.go'],
			['if list is [figure.Blank, ', '...', 'keyword.operator.ellipsis.go'],
			['if list is [figure.Blank, ...', 'others', 'variable.other.go'],
			['return match u { ', 'user', 'entity.name.type.go'],
			['return match u { user{', 'name', 'variable.other.property.go'],
			['return match u { user{name: "a"} ', '=>', 'keyword.operator.arrow.gty'],
			['return match u { user{name: "a"} => "one", user{name: ', 'n', 'variable.other.go'],
			['return v is ', '*', 'keyword.operator.address.go'],
			['return v is *', 'user', 'entity.name.type.go'],
			['return v is *user || v is []*', 'cache', 'entity.name.type.go'],
			['return v is *user || v is []*cache[string, ', 'account', 'entity.name.type.go'],
			['return v is *user || v is []*cache[string, account] || v is ', 'int', 'storage.type.numeric.go'],
			['if v is ', '*', 'keyword.operator.address.go'],
			['if v is *', 'user', 'entity.name.type.go'],
			['if v is *user{', 'name', 'variable.other.property.go'],
			['if v is *user{name: ', 'first', 'variable.other.go'],
			['return match v { *', 'user', 'entity.name.type.go'],
			['return match v { *user{', 'name', 'variable.other.property.go'],
			['return match v { *user{name: ', 'n', 'variable.other.go'],
			['return match v { *user{name: n} ', '=>', 'keyword.operator.arrow.gty'],
			['enum failure ', 'error', 'storage.type.error.go'],
			['enum failure error {\n\t', 'Missing', 'entity.name.function.support.go'],
			['Missing(kind string, id int) ', '=', 'keyword.operator.assignment.go'],
			['= $"no {', 'kind', 'variable.other.go'],
			['= $"no {kind} {id', ':03d', 'constant.other.placeholder.gty'],
			['$"broken: {cause', ':w', 'constant.other.placeholder.gty'],
			['$"broken: {cause:w}" ', '//', 'punctuation.definition.comment.go'],
			['return match err { failure.Missing(', 'kind', 'variable.parameter.go'],
			['return match err { failure.Missing(kind string, _) ', '=>', 'keyword.operator.arrow.gty'],
			['where name = ', '{', 'punctuation.definition.template-expression.begin.gty'],
			['where name = {u.', 'name', 'variable.other.go'],
			['where name = {u.name', ':?', 'constant.other.placeholder.gty'],
			['where name = {u.name:?', '}', 'punctuation.definition.template-expression.end.gty'],
			['where name = {u.name:?}', 'and id =', 'string.quoted.double.gty'],
			['where id = {id', ':$', 'constant.other.placeholder.gty'],
			['where id = {id:$', '}', 'punctuation.definition.template-expression.end.gty'],
			['where id = {id:$} ', 'order by', 'string.quoted.raw.gty'],
			['first, second := ', 'go', 'keyword.control.go'],
			['first, second := go (', 'opened', 'entity.name.function.support.go'],
			['go (opened(paths[0]), opened(paths[1]))', '?', 'keyword.operator.try.gty'],
			['go (opened(paths[0]), opened(paths[1]))? "both"\n\t', 'go', 'keyword.control.go'],
			['go (first.stop(), ', 'func', 'keyword.function.go'],
			['go (first.stop(), func() { second.next = first }())\n\treturn ', 'go', 'keyword.control.go'],
			['go(first.stop(), opened("b"), ', '//', 'punctuation.definition.comment.go'],
			['servers := ', 'go', 'keyword.control.go'],
			['servers := go(', 'most', 'variable.other.go'],
			['servers := go(most) ', 'for', 'keyword.control.go'],
			['servers := go(most) for ', 'i', 'variable.other.assignment.go'],
			['servers := go(most) for i, path := ', 'range', 'keyword.control.go'],
			['{ continue } ', '//', 'punctuation.definition.comment.go'],
			['$"number {i}"\n\t}', '?', 'keyword.operator.try.gty'],
			['$"number {i}"\n\t}? "all"\n\t', 'go', 'keyword.control.go'],
			['"all"\n\tgo ', 'for', 'keyword.control.go'],
			['range servers { s.', 'stop', 'entity.name.function.support.go'],
			['s.stop() }\n\treturn ', 'go', 'keyword.control.go'],
			['s.stop() }\n\treturn go ', 'for', 'keyword.control.go'],
			['slices.Values(paths) { opened(path) } ', '//', 'punctuation.definition.comment.go'],
			['range paths {\n\t\t', 'use', 'keyword.control.use.gty'],
			['range paths {\n\t\tuse ', 'f', 'variable.other.assignment.go'],
			['range paths {\n\t\tuse f := ', 'opened', 'entity.name.function.support.go'],
			['if len(', 'used', 'variable.other.go'],
			['if len(used) > 0 { ', 'use', 'keyword.control.use.gty'],
			['s.stop(f) }\n\t}\n\t', 'use', 'keyword.control.use.gty'],
			['use s := (opened("a"))? ', '//', 'punctuation.definition.comment.go'],
			['@[', 'implements', 'entity.other.attribute-name.gty'],
			['@[implements: ', 'cache', 'entity.name.type.go'],
			['@[implements: cache[', 'string', 'storage.type.string.go'],
			['@[implements: cache[string, []int], ', 'interface', 'keyword.interface.go'],
			['get(key string) []int }, ', '//', 'punctuation.definition.comment.go'],
			['get(key string) []int }, // why\n\t', 'titled', 'entity.name.type.go'],
			['get(key string) []int }, // why\n\ttitled', ']', 'punctuation.definition.attribute.end.gty'],
			['titled]\n', 'type', 'keyword.type.go'],
			['titled]\ntype ', 'shelf', 'entity.name.type.go'],
			['@[implements: error] ', 'type', 'keyword.type.go'],
			['@[implements: error] type ', 'fault', 'entity.name.type.go'],
			['$"/users/{', 'id', 'variable.parameter.go'],
			['$"/users/{id ', 'user', 'entity.name.type.go'],
			['$"/users/{id user}/{n ', 'int', 'storage.type.numeric.go'],
			['$`{first} {_ int}\n{when time.', 'Duration', 'entity.name.type.go'],
			['$`{first} {_ int}\n{when time.Duration}` ', '=>', 'keyword.operator.arrow.gty'],
			['user{$"{first ', 'in', 'keyword.operator.in.gty'],
			['const usage = ', '"""', 'punctuation.definition.string.begin.gty'],
			['const usage = """\n', 'usage: "colors" [', 'string.quoted.triple.gty'],
			['const usage = """\nusage: "colors" [', '%d', 'constant.other.placeholder.go'],
			['"colors" [%d] return {names}\n', 'a \'b\' "\\n', 'string.quoted.triple.gty'],
			['a \'b\' "\\n', '""""', 'punctuation.definition.string.end.gty'],
			['a \'b\' "\\n""""\n', 'func', 'keyword.function.go'],
			['fmt.Printf("""\nwith %d names\n""", ', 'len', 'entity.name.function.support.builtin.go'],
			['return ', '$"""', 'punctuation.definition.string.begin.gty'],
			['return $"""\nDear "{to.', 'name', 'variable.other.go'],
			['return $"""\nDear "{to.name}", ', '{{', 'constant.character.escape.gty'],
			['return $"""\nDear "{to.name}", {{', 'names', 'string.quoted.triple.gty'],
			['are {len(names)', ':03d', 'constant.other.placeholder.gty'],
			['are {len(names):03d}:\n{', 'match', 'keyword.control.match.gty'],
			['=> "nobody",\n[one, ...] => $"', 'only', 'string.quoted.double.gty'],
			['}} and {to}', '"""""', 'punctuation.definition.string.end.gty'],
			['}} and {to}""""" ', '+', 'keyword.operator.arithmetic.go'],
			['return s is $"""\nDear {', 'name', 'variable.parameter.go'],
			['return s is $"""\nDear {name ', 'string', 'storage.type.string.go'],
			['return s is $"""\nDear {name string}, {_}\n""" && name ', 'in', 'keyword.operator.in.gty'],
			['type patch struct {\n', 'name', 'variable.other.property.go'],
			['type patch struct {\nname', '?', 'keyword.operator.try.gty'],
			['type patch struct {\nname? ', 'string', 'storage.type.string.go'],
			['`json:"name"`\nemail', '?', 'keyword.operator.try.gty'],
			['`json:"name"`\nemail? ', '*', 'keyword.operator.address.go'],
			['email? *string\n', 'tags', 'variable.other.property.go'],
			['email? *string\ntags? map[string]', 'user', 'entity.name.type.go'],
			['return p.name ', '??', 'keyword.operator.coalesce.gty'],
		]) {
			assert.strictEqual(scope(after, word), want, `${word} after ${after}`);
		}
	});

	test('assert has its color', async () => {
		const scope = await scopes('colors_test.gty');
		const keyword = 'keyword.control.assert.gty';
		for (const [after, word, want] of [
			['struct { *testing.T ', 'check', 'variable.other.property.go'],
			['list []rune) { ', 'assert', keyword],
			['assert s.ok\n', 'assert', keyword],
			['if s.ok { ', 'assert', keyword],
			['} else { ', 'assert', keyword],
			['== $"{n}" }', 'assert', keyword],
			['&& len(list) == 4', 'assert', keyword],
			['assert *n == 5', 'assert', keyword],
			['-*n == 6, "negative"', 'assert', keyword],
			['switch *n { case 8: ', 'assert', keyword],
			['case 8: assert figure.Blank ', 'is', 'keyword.operator.is.gty'],
			['at.name == "c" } ', 'assert', keyword],
			['[...]int{1, 10} ', 'assert', keyword],
			['*n == 11 ', 'assert', keyword],
			['assert (s.ok) ', 'assert', keyword],
		]) {
			assert.strictEqual(scope(after, word), want, `${word} after ${after}`);
		}
	});

	// If the grammar does not see where something ends, it gives its color to the
	// comments that follow.
	test('the comments and the strings with values of the examples have their colors', async () => {
		const examples = path.resolve(__dirname, '..', '..', '..', '..', '..', 'examples');
		const names = fs.readdirSync(examples, { recursive: true, encoding: 'utf8' }).filter((name) => name.endsWith('.gty'));
		assert.ok(names.length > 30, `${names.length} examples`);
		for (const name of names) {
			const uri = vscode.Uri.file(path.join(examples, name));
			const tokens = await vscode.commands.executeCommand<{ c: string; t: string }[]>('_workbench.captureSyntaxTokens', uri);
			const got = tokens.filter(({ t }) => t.includes(' comment.')).map(({ c }) => c).join('');
			const text = fs.readFileSync(uri.fsPath, 'utf8');
			const want = text.split('\n').map((line) => /(^|[\t ])\/\/(\s.*)?$/.exec(line)?.[0].trim() ?? '').join('');
			assert.strictEqual(got.replace(/\s/g, ''), want.replace(/\s/g, ''), name);

			// Those between three quotes have the same punctuation, also without values.
			const code = text.replace(/^\/\/.*/gm, '');
			const count = (re: RegExp) => code.match(re)?.length ?? 0;
			const strings = count(/\$["`]/g) + count(/"""/g) / 2 - count(/\$"""/g);
			for (const end of ['begin', 'end']) {
				const found = tokens.filter(({ t }) => t.endsWith(`punctuation.definition.string.${end}.gty`));
				assert.strictEqual(found.length, strings, `${end} of the strings with values of ${name}`);
			}
		}
	});

	test('a .gty file nobody opened gets its errors', async () => {
		const diags = await waitFor('diagnostics on bad/bad.gty', () => {
			const d = vscode.languages.getDiagnostics(file('bad/bad.gty'));
			return d.length > 0 ? d : undefined;
		});
		assert.strictEqual(diags.length, 1, JSON.stringify(diags));
		assert.match(diags[0].message, /cannot use "s"/);
		assert.strictEqual(diags[0].range.start.line, 2);
	});

	test('a .go file sees what a .gty file declares', async () => {
		const use = await vscode.workspace.openTextDocument(file('use.go'));
		await vscode.window.showTextDocument(use);
		const atGreet = new vscode.Position(2, 28); // in Greet("x")

		const hovers = await waitFor('a hover on Greet', async () => {
			const h = await vscode.commands.executeCommand<vscode.Hover[]>('vscode.executeHoverProvider', use.uri, atGreet);
			return h.length > 0 ? h : undefined;
		});
		const text = hovers
			.flatMap((h) => h.contents)
			.map((c) => (typeof c === 'string' ? c : c.value))
			.join('\n');
		assert.match(text, /Greet returns a greeting/);

		const atFarewell = new vscode.Position(4, 30); // in Farewell("x")
		for (const [at, name] of [[atGreet, 'lib.gty'], [atFarewell, 'farewell.goty']] as const) {
			const defs = await vscode.commands.executeCommand<(vscode.Location | vscode.LocationLink)[]>(
				'vscode.executeDefinitionProvider',
				use.uri,
				at,
			);
			const targets = defs.map((d) => ('targetUri' in d ? d.targetUri : d.uri).fsPath);
			assert.deepStrictEqual(targets, [file(name).fsPath]);
		}

		// Without the files of goty, Greet would be undefined; a second gopls
		// (vscode-go's) would say so.
		let errors: string[] = [];
		await waitFor('use.go without errors', () => {
			errors = vscode.languages
				.getDiagnostics(use.uri)
				.filter((d) => d.severity === vscode.DiagnosticSeverity.Error)
				.map((d) => `${d.source}: ${d.message}`);
			return errors.length === 0 ? true : undefined;
		}).catch((err) => assert.fail(`${err}; errors: ${errors.join('; ')}`));
	});

	test('.gty files are formatted as goty fmt does', async () => {
		const doc = await vscode.workspace.openTextDocument(file('unformatted.gty'));
		const edits = await waitFor('the edits that format unformatted.gty', async () => {
			const e = await vscode.commands.executeCommand<vscode.TextEdit[]>('vscode.executeFormatDocumentProvider', doc.uri, {
				insertSpaces: false,
				tabSize: 4,
			});
			return e && e.length > 0 ? e : undefined;
		});
		const edit = new vscode.WorkspaceEdit();
		edit.set(doc.uri, edits);
		await vscode.workspace.applyEdit(edit);
		assert.strictEqual(doc.getText(), 'package m\n\nfunc unformatted() int { return 1 }\n');
		assert.strictEqual(
			vscode.workspace.getConfiguration('editor', { uri: doc.uri, languageId: 'goty' }).get('formatOnSave'),
			true,
		);
		// Leave the fixture as it was.
		await vscode.window.showTextDocument(doc);
		await vscode.commands.executeCommand('workbench.action.revertAndCloseActiveEditor');
	});

	test('formatting a file with syntax errors gives no notification', async () => {
		// The tests are in the directory of the extension, so VS Code gives them
		// the same API as to its language client.
		const shown: string[] = [];
		const { showErrorMessage } = vscode.window;
		vscode.window.showErrorMessage = async (message: string) => {
			shown.push(message);
			return undefined;
		};
		try {
			const editor = await vscode.window.showTextDocument(file('unformatted.gty'));
			const { document } = editor;
			await editor.edit((e) => e.insert(document.lineAt(document.lineCount - 1).range.end, '\n}\n'));
			const edits = await vscode.commands.executeCommand<vscode.TextEdit[] | undefined>(
				'vscode.executeFormatDocumentProvider',
				document.uri,
				{ insertSpaces: false, tabSize: 4 },
			);
			assert.deepStrictEqual(edits ?? [], []);
			const diags = await waitFor('the syntax error of unformatted.gty', () => {
				const d = vscode.languages.getDiagnostics(document.uri);
				return d.length > 0 ? d : undefined;
			});
			assert.match(diags[0].message, /expected declaration, found '}'/);
			assert.deepStrictEqual(shown, []);
		} finally {
			vscode.window.showErrorMessage = showErrorMessage;
			await vscode.commands.executeCommand('workbench.action.revertAndCloseActiveEditor');
		}
	});

	// savesFormatted adds a declaration without format to a copy of the file, saves
	// it, and checks that its text is want. The copy is in a directory of its own:
	// when something other than the editor writes the file that the editor saves,
	// VS Code sometimes refuses to save it, or does not end.
	let copies = 0;
	async function savesFormatted(original: vscode.Uri, want: string, declaration = 'var  _ = 1'): Promise<void> {
		const uri = vscode.Uri.joinPath(original, '..', `copy${++copies}`, path.basename(original.path));
		await vscode.workspace.fs.copy(original, uri);
		const editor = await vscode.window.showTextDocument(uri);
		try {
			const end = editor.document.lineAt(editor.document.lineCount - 1).range.end;
			await editor.edit((e) => e.insert(end, `\n${declaration}\n`));
			let text = '';
			await waitFor(`${uri.path} saved with its format`, async () => {
				await vscode.commands.executeCommand('workbench.action.files.save');
				text = editor.document.getText().replaceAll('\r\n', '\n');
				return text === want ? true : undefined;
			}, 30_000).catch((err) => assert.fail(`${err}; its text: ${JSON.stringify(text)}, saved: ${!editor.document.isDirty}`));
		} finally {
			await vscode.commands.executeCommand('workbench.action.revertAndCloseActiveEditor');
		}
	}

	test('saving a .gty file formats it, whatever formats the other files', async () => {
		const config = vscode.workspace.getConfiguration('editor');
		await config.update('defaultFormatter', 'vscode.json-language-features', vscode.ConfigurationTarget.Global);
		try {
			await savesFormatted(file('unformatted.gty'), 'package m\n\nfunc unformatted() int { return 1 }\n\nvar _ = 1\n');
		} finally {
			await config.update('defaultFormatter', undefined, vscode.ConfigurationTarget.Global);
		}
	});

	test('saving a .gty file puts the values inside its strings', async () => {
		await savesFormatted(
			file('unformatted.gty'),
			'package m\n\nimport "fmt"\n\nfunc unformatted() int { return 1 }\n\nfunc say(n int) { fmt.Print($"as {n}") }\n',
			'func say(n int) { fmt.Printf("as %v", n) }',
		);
	});

	test('saving a .go file formats it', async function () {
		if (!vscode.extensions.getExtension('golang.go')) {
			this.skip(); // without it, VS Code does not format on save by default
		}
		const uri = file('use.go');
		const text = new TextDecoder().decode(await vscode.workspace.fs.readFile(uri)).replaceAll('\r\n', '\n');
		await savesFormatted(uri, text + '\nvar _ = 1\n');
	});

	test('a goty-lsp that does not start gives a message, and the next one starts', async () => {
		const shown: string[] = [];
		const { showErrorMessage } = vscode.window;
		vscode.window.showErrorMessage = async (message: string) => {
			shown.push(message);
			return undefined;
		};
		const config = vscode.workspace.getConfiguration('goty');
		try {
			await config.update('lspPath', file('lib.gty').fsPath, vscode.ConfigurationTarget.Workspace);
			await vscode.commands.executeCommand('goty.restartLanguageServer');
			assert.ok(shown.some((m) => /^Goty: .*lib\.gty does not start \(.+\)/.test(m)), JSON.stringify(shown));
		} finally {
			vscode.window.showErrorMessage = showErrorMessage;
			await config.update('lspPath', undefined, vscode.ConfigurationTarget.Workspace);
		}
		await vscode.commands.executeCommand('goty.restartLanguageServer');
		await waitFor('a hover on Greet', async () => {
			const at = new vscode.Position(2, 28);
			const h = await vscode.commands.executeCommand<vscode.Hover[]>('vscode.executeHoverProvider', file('use.go'), at);
			return h.length > 0 ? h : undefined;
		});
	});

	test("gopls's commands run through goty-lsp", async () => {
		const result = await vscode.commands.executeCommand<{ Packages: string[] }>('gopls.list_known_packages', {
			URI: file('use.go').toString(),
		});
		assert.ok(result.Packages.includes('fmt'), JSON.stringify(result));
	});

	test("vscode-go's language server and formatter are off in the workspace", function () {
		if (!vscode.extensions.getExtension('golang.go')) {
			this.skip();
		}
		const v = vscode.workspace.getConfiguration('go').inspect<boolean>('useLanguageServer');
		assert.strictEqual(v?.workspaceValue, false);
		const f = vscode.workspace.getConfiguration('editor', { languageId: 'go' }).inspect<string>('defaultFormatter');
		assert.strictEqual(f?.workspaceLanguageValue, 'goty.goty');
		for (const name of ['buildOnSave', 'vetOnSave', 'lintOnSave']) {
			assert.strictEqual(vscode.workspace.getConfiguration('go').inspect<string>(name)?.workspaceValue, 'off', name);
		}
	});

	// vscode-go builds with the go command, for which Greet is undefined.
	test('saving a .go file that uses a .gty file gives no errors', async function () {
		if (!vscode.extensions.getExtension('golang.go')) {
			this.skip();
		}
		const editor = await vscode.window.showTextDocument(file('use.go'));
		const { document } = editor;
		const seen = new Set<string>();
		const changes = vscode.languages.onDidChangeDiagnostics(() => {
			for (const d of vscode.languages.getDiagnostics(document.uri)) {
				seen.add(`${d.source}: ${d.message}`);
			}
		});
		try {
			await editor.edit((e) => e.insert(document.lineAt(document.lineCount - 1).range.end, '\n// saved\n'));
			assert.ok(await document.save());
			await new Promise((resolve) => setTimeout(resolve, 5000)); // for what should not come
		} finally {
			changes.dispose();
		}
		assert.deepStrictEqual([...seen], []);
	});
});
