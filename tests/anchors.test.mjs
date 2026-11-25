import { test } from 'node:test';
import assert from 'node:assert/strict';
import { makeAnchor, locateAnchor, findMatches } from '../src/lib/anchors.ts';

test('anchors relocate after text is inserted before a selection', () => {
  const source = '第一段。这里是需要批注的文字。最后一段。';
  const start = source.indexOf('需要批注');
  const anchor = makeAnchor(source, start, start + 8);
  const next = '新增加的一段。\n' + source;
  const located = locateAnchor(next, anchor);
  assert.equal(next.slice(located.start, located.end), anchor.quote);
  assert.equal(located.start, start + '新增加的一段。\n'.length);
});
test('repeated phrases use their own surrounding context', () => {
  const source = '第一次：同一句话，接着是开头。\n第二次：同一句话，这里是结尾。';
  const start = source.lastIndexOf('同一句话');
  const anchor = makeAnchor(source, start, start + 4);
  const edited = '额外段落'.repeat(20) + source;
  assert.equal(locateAnchor(edited, anchor).start, edited.lastIndexOf('同一句话'));
});
test('removed or modified selections are retained as unlocated', () => {
  const anchor = makeAnchor('值得细读的句子', 0, 7);
  assert.equal(locateAnchor('已经删除的句子', anchor), null);
  assert.equal(locateAnchor('abc', { quote: '', start: 0, prefix: '', suffix: '' }), null);
});
test('anchors span blocks and preserve emoji UTF-16 offsets', () => {
  const source = '开始🌿\n第一段。\n第二段。\n结束';
  const start = source.indexOf('🌿'), end = source.indexOf('结束');
  const anchor = makeAnchor(source, start, end);
  const edited = '新增\n' + source;
  assert.deepEqual(locateAnchor(edited, anchor), { start: start + 3, end: end + 3 });
});
test('search treats punctuation literally and keeps Unicode offsets', () => {
  assert.deepEqual(findMatches('A.B a.b [a]', 'a.b'), [{ start: 0, end: 3 }, { start: 4, end: 7 }]);
  assert.deepEqual(findMatches('A.B a.b', 'a.b', true), [{ start: 4, end: 7 }]);
  assert.deepEqual(findMatches('İx iX', 'x'), [{ start: 1, end: 2 }, { start: 4, end: 5 }]);
  assert.deepEqual(findMatches('anything', ''), []);
});
