"""Synthetic unittest.TestCase fixtures used to drive NDJSONResult in
test_result.py.

Deliberately named ``fixtures.py`` (not ``test_*.py``) so unittest's
discover mechanism never picks these up as real tests to run on their own
-- they are only ever run indirectly, wrapped in a unittest.TestSuite
driven by NDJSONResult inside test_result.py's own test methods.
"""
import unittest


class PassingCase(unittest.TestCase):
    def test_ok(self):
        self.assertEqual(1 + 1, 2)


class FailingCase(unittest.TestCase):
    def test_fail(self):
        self.assertEqual(1, 2, "expected mismatch")


class ErroringCase(unittest.TestCase):
    def test_error(self):
        raise RuntimeError("boom")


class SkippedCase(unittest.TestCase):
    @unittest.skip("not relevant")
    def test_skip(self):
        pass


class ExpectedFailureCase(unittest.TestCase):
    @unittest.expectedFailure
    def test_expected_failure(self):
        self.assertEqual(1, 2)


class UnexpectedSuccessCase(unittest.TestCase):
    @unittest.expectedFailure
    def test_unexpected_success(self):
        self.assertEqual(1, 1)


class SubTestCase(unittest.TestCase):
    def test_with_subtests(self):
        for value in (1, 2, 3):
            with self.subTest(value=value):
                if value == 2:
                    self.fail("value 2 always fails")
