#!/usr/bin/env python3
"""Build the Gutenberg selections and complete text catalog from Project Gutenberg's CC0 metadata (2026-11-15).
Run with a local copy of https://www.gutenberg.org/cache/epub/feeds/rdf-files.tar.bz2.
Only the book list is embedded in Ark. The mirrors supply the books at install time.
"""
import gzip
import json
import sys
import tarfile
import xml.etree.ElementTree as ET
from pathlib import Path

CAT = Path(__file__).resolve().parent.parent / 'catalog'
NS = dict(pg='http://www.gutenberg.org/2009/pgterms/', d='http://purl.org/dc/terms/',
          r='http://www.w3.org/1999/02/22-rdf-syntax-ns#', a='http://purl.org/dc/dcam/')


def read(data):
    if b'>en<' not in data:
        return
    book = ET.fromstring(data).find('pg:ebook', NS)

    def field(path):
        return ' '.join(book.findtext(path, '', NS).split())

    languages = [v.text for v in book.findall('d:language/r:Description/r:value', NS)]
    if (field('d:type/r:Description/r:value') != 'Text'
            or 'en' not in languages
            or field('d:rights') != 'Public domain in the USA.'):
        return
    number = int(book.get('{%s}about' % NS['r']).split('/')[-1])
    classes = [s.findtext('r:value', '', NS) for s in book.findall('d:subject/r:Description', NS)
               if s.find('a:memberOf', NS).get('{%s}resource' % NS['r']).endswith('/LCC')]
    files = {f.get('{%s}about' % NS['r']).split('/')[-1]: int(f.findtext('d:extent', '0', NS))
             for f in book.findall('d:hasFormat/pg:file', NS)}
    size = files.get(f'pg{number}-h.zip', 0) if languages[0] == 'en' else 0
    html = files.get(f'{number}.html.images')
    if html and field('d:title'):
        return (number, int(field('pg:downloads') or 0), size, html, classes,
                field('d:title').replace(' $b ', ' ').replace(' $c ', ' '),
                field('d:creator/pg:agent/pg:name') or 'Unknown')


def select(ranked, full):
    # Discount repeat authors so a prolific writer cannot fill a whole shelf.
    # Ignore alternate editions of the same work.
    authors, seen, candidates = {}, set(), []
    for number, downloads, size, html, classes, title, author in ranked:
        if not size:
            continue
        key = (author, title.lower().split(':')[0].strip())
        if key in seen or size > 60 << 20:
            continue
        seen.add(key)
        score = downloads / (1 + 3 * authors.get(author, 0))
        candidates.append((-score, size, html, dict(id=number, title=title, author=author)))
        authors[author] = authors.get(author, 0) + 1
    candidates.sort(key=lambda c: c[0])

    levels, books, used, text_size = [], [], 0, 0
    for divisor in (10000, 1000, 100, 10):
        budget = full // divisor
        remaining = []
        for rank, size, html, book in candidates:
            # Keep a favourite even when its pictures alone would swamp a tiny shelf.
            if size > budget and html < size // 3 and used + html <= budget:
                size = html
                book['textOnly'] = True
            if used + size > budget:
                remaining.append((rank, size, html, book))
                continue
            used += size
            # Mirrors gzip standalone HTML. Where the whole ZIP is smaller
            # than the raw HTML, use it as an upper estimate for the transfer.
            text_size += min(html, size)
            books.append(book)
        candidates = remaining
        levels.append(dict(count=len(books), size=used, textSize=text_size))
    return levels, books


def generate(records):
    ranked = sorted(records, key=lambda b: (-b[1], b[0]))
    sizes = {e['n']: e['z'] for e in json.loads((CAT / 'kiwix-snapshot.json').read_text())['entries']}
    lines = []
    # Keep every eligible HTML edition, even alternate editions and books
    # without a ZIP. Store shared book metadata only once across subjects.
    texts = {n: dict(id=n, title=title, author=author, groups=[])
             for n, _, _, _, _, title, author in ranked}
    for item in json.loads((CAT / 'catalog.json').read_text())['items']:
        name = item['sources'][0].get('kiwix', '')
        if not name.startswith('gutenberg_en_'):
            continue
        subject = name.split('_')[-1].split('-')[-1].upper()
        prefixes = tuple('CDEF') if subject == 'CDEF' else (subject,)
        matches = [b for b in ranked if subject == 'ALL' or any(c.startswith(prefixes) for c in b[4])]
        for b in matches:
            texts[b[0]]['groups'].append(item['id'])
        levels, books = select(matches, sizes[name])
        print(subject, sizes[name], levels, [b['title'][:30] for b in books[:3]])
        title = item['title'] if subject != 'ALL' else 'Gutenberg: English books'
        header = json.dumps(dict(title=title, levels=levels, textCount=len(matches),
                                 textSize=sum(b[3] for b in matches)), ensure_ascii=False)
        entries = ',\n'.join('  ' + json.dumps(b, ensure_ascii=False, separators=(',', ':')) for b in books)
        lines.append(' "' + item['id'] + '": ' + header[:-1] + ', "books": [\n' + entries + '\n ]}')
    (CAT / 'gutenberg.json').write_text('{\n' + ',\n'.join(lines) + '\n}\n')

    ordered = sorted(texts.values(), key=lambda b: (b['title'].lower(), b['id']))
    with gzip.GzipFile(CAT / 'gutenberg-text.json.gz', 'wb', mtime=0) as f:
        for book in ordered:
            f.write((json.dumps(book, ensure_ascii=False, separators=(',', ':')) + '\n').encode())


if __name__ == '__main__':
    with tarfile.open(sys.argv[1], mode='r|bz2') as tar:
        records = (read(tar.extractfile(m).read()) for m in tar if m.isfile())
        generate(filter(None, records))
