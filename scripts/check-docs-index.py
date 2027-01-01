#!/usr/bin/env python3
"""Check that docs/README.md links to every reference page.

The pages are the .md files directly under docs/ and docs/development/. Other
subdirectories, such as plans/ and releases/, hold records rather than reference
pages; README.md links to the ones worth finding and this does not check them.
"""
from pathlib import Path
import re
import sys

INDEX = 'README.md'
DIRECTORIES = ('.', 'development')
LINK = re.compile(r'\]\(([^)#\s]+\.md)(?:#[^)\s]*)?\)')


def missing_pages(docs):
    linked = {(docs / target).resolve() for target in LINK.findall((docs / INDEX).read_text(encoding='utf-8'))}
    pages = [page for directory in DIRECTORIES for page in sorted((docs / directory).glob('*.md'))]
    return [page.relative_to(docs).as_posix() for page in pages
            if page != docs / INDEX and page.resolve() not in linked]


def main():
    missing = missing_pages(Path(__file__).resolve().parent.parent / 'docs')
    for page in missing:
        print(f'docs/{INDEX} does not link to {page}', file=sys.stderr)
    return 1 if missing else 0


if __name__ == '__main__':
    sys.exit(main())
