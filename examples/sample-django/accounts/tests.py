"""Account tests -- 6 tests covering the remaining outcome states.

One test ERRORS (an unexpected exception, not an assertion) and one is
SKIPPED, so between the three apps the suite produces every state the TUI
renders: pass, fail, error, skip. Set DEMO_ALL_GREEN=1 to make the erroring
test pass; the skip stays a skip on purpose.
"""
import os

from django.test import TestCase
from unittest import skip

from accounts.models import Profile

ALL_GREEN = os.environ.get("DEMO_ALL_GREEN") == "1"


class ProfileTests(TestCase):
    def setUp(self):
        self.profile = Profile.objects.create(
            username="ada.lovelace", email="ada@example.com"
        )

    def test_display_name_humanizes_the_username(self):
        self.assertEqual(self.profile.display_name, "Ada Lovelace")

    def test_profiles_start_unverified(self):
        self.assertFalse(self.profile.is_verified)
        self.assertEqual(self.profile.login_count, 0)

    def test_verify_persists_the_flag(self):
        self.profile.verify()
        self.profile.refresh_from_db()
        self.assertTrue(self.profile.is_verified)

    def test_record_login_increments_the_counter(self):
        self.profile.verify()
        self.profile.record_login()
        self.profile.record_login()
        self.profile.refresh_from_db()
        self.assertEqual(self.profile.login_count, 2)


class ProfileLoginPolicyTests(TestCase):
    @classmethod
    def setUpTestData(cls):
        cls.profile = Profile.objects.create(
            username="grace.hopper", email="grace@example.com"
        )

    def test_unverified_login_raises(self):
        """ERRORS BY DEFAULT -- see the module docstring."""
        if ALL_GREEN:
            with self.assertRaises(PermissionError):
                self.profile.record_login()
            return
        # The sample bug: the exception is never caught, so this surfaces as
        # an ERROR (not a failure) with the real PermissionError traceback.
        self.profile.record_login()

    @skip("demonstrates how a skipped test is reported")
    def test_password_reset_flow(self):
        self.fail("never executed -- the test is skipped")
