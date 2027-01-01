import importlib.util
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('docs_index', Path(__file__).with_name('check-docs-index.py'))
docs_index = importlib.util.module_from_spec(spec)
spec.loader.exec_module(docs_index)


class DocsIndexTests(unittest.TestCase):
    def missing(self, index, *pages):
        with tempfile.TemporaryDirectory() as root:
            docs = Path(root)
            for page in pages:
                (docs / page).parent.mkdir(exist_ok=True)
                (docs / page).write_text('# Page\n', encoding='utf-8')
            (docs / 'README.md').write_text(index, encoding='utf-8')
            return docs_index.missing_pages(docs)

    def test_linked_pages_pass(self):
        index = '[a](a.md) and [b](b.md#part)\n| [ci](development/ci.md) | CI |\n'
        self.assertEqual(self.missing(index, 'a.md', 'b.md', 'development/ci.md'), [])

    def test_unlinked_pages_are_reported(self):
        index = '[a](a.md), and b.md only by name\n'
        self.assertEqual(self.missing(index, 'a.md', 'b.md', 'development/ci.md'), ['b.md', 'development/ci.md'])

    def test_same_name_in_another_directory_does_not_count(self):
        self.assertEqual(self.missing('[ci](development/ci.md)\n', 'ci.md', 'development/ci.md'), ['ci.md'])

    def test_records_are_not_checked(self):
        self.assertEqual(self.missing('', 'plans/a.md', 'releases/v1.md'), [])


if __name__ == '__main__':
    unittest.main()
