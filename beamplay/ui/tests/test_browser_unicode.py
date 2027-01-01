"""Unicode numeric names and listing errors always finish browser requests."""

import os
import unittest
from unittest.mock import patch

from helpers import qapp, spin, tmpdir
from beamplay_ui.browser import FolderModel, list_folder
from beamplay_ui.natsort import natsorted


class UnicodeNumericFolder(unittest.TestCase):
    def setUp(self):
        qapp()
        self.d = tmpdir()
        os.mkdir(os.path.join(self.d, "①"))

    def test_listing_accepts_a_circled_number_folder_name(self):
        self.assertEqual(list_folder(self.d), (["①"], []))

    def test_browser_finishes_listing_the_folder(self):
        model = FolderModel(watch=False)
        try:
            self.assertTrue(model.setFolder(self.d))
            self.assertTrue(spin(lambda: not model.loading, timeout=2),
                            "a valid folder name must not strand the listing worker")
            self.assertEqual(model.pathAt(0), os.path.join(self.d, "①"))
        finally:
            model.shutdown()

    def test_decimal_runs_sort_numerically_and_symbols_stay_text(self):
        self.assertEqual(natsorted(["ep١٠", "ep２", "ep1"]), ["ep1", "ep２", "ep١٠"])
        for name in ("①", "²", "①2"):
            with self.subTest(name=name):
                self.assertEqual(natsorted([name]), [name])

    def test_unexpected_listing_error_reaches_the_model(self):
        model = FolderModel(watch=False)
        try:
            with patch("beamplay_ui.browser.list_folder", side_effect=ValueError("listing failed")):
                self.assertTrue(model.setFolder(self.d))
                self.assertTrue(spin(lambda: not model.loading))
            self.assertIn("listing failed", model.error)
            self.assertEqual(model.count, 0)
        finally:
            model.shutdown()


if __name__ == "__main__":
    unittest.main()
