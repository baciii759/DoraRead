// Small synthetic PDFs, containing no user documents or bundled font files.
export function testPDF({ pages = 3, scanned = false } = {}) {
  const objects = [], add = text => { objects.push(text); return objects.length; };
  const catalog = add(''), root = add('');
  const latin = add('<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>');
  const cmapText = '/CIDInit /ProcSet findresource begin 12 dict begin begincmap /CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def /CMapName /Identity-UCS def /CMapType 2 def 1 begincodespacerange <0000> <FFFF> endcodespacerange 1 beginbfrange <0000> <FFFF> <0000> endbfrange endcmap CMapName currentdict /CMap defineresource pop end end';
  const cmap = add(`<< /Length ${cmapText.length} >>\nstream\n${cmapText}\nendstream`);
  const descendant = add('<< /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 4 >> /DW 1000 >>');
  const chinese = add(`<< /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UCS2-H /DescendantFonts [${descendant} 0 R] /ToUnicode ${cmap} 0 R >>`);
  const kids = [];
  for (let number = 1; number <= pages; number++) {
    const cn = '中文解析验证。此处可以评论和提问。';
    const hex = [...cn].map(char => char.charCodeAt(0).toString(16).padStart(4, '0')).join('');
    const commands = scanned ? '0.85 0.91 0.87 rg 60 500 470 220 re f' : `BT /F1 20 Tf 60 750 Td (PDF Reader Page ${number}) Tj 0 -40 Td /F1 13 Tf (A selected paragraph for comments and AI questions.) Tj 0 -35 Td /F2 14 Tf <${hex}> Tj 0 -60 Td /F1 12 Tf (Page ${number}: searchable content and stable reading position.) Tj ET`;
    const stream = add(`<< /Length ${Buffer.byteLength(commands)} >>\nstream\n${commands}\nendstream`);
    kids.push(add(`<< /Type /Page /Parent ${root} 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 ${latin} 0 R /F2 ${chinese} 0 R >> >> /Contents ${stream} 0 R >>`));
  }
  objects[catalog - 1] = `<< /Type /Catalog /Pages ${root} 0 R >>`;
  objects[root - 1] = `<< /Type /Pages /Count ${pages} /Kids [${kids.map(id => `${id} 0 R`).join(' ')}] >>`;
  let pdf = '%PDF-1.4\n', offsets = [0];
  objects.forEach((object, index) => { offsets.push(Buffer.byteLength(pdf)); pdf += `${index + 1} 0 obj\n${object}\nendobj\n`; });
  const xref = Buffer.byteLength(pdf);
  pdf += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n${offsets.slice(1).map(value => `${String(value).padStart(10, '0')} 00000 n \n`).join('')}trailer\n<< /Size ${objects.length + 1} /Root ${catalog} 0 R >>\nstartxref\n${xref}\n%%EOF`;
  return Buffer.from(pdf);
}
