from django.test import TestCase


class SimpleMathTest(TestCase):
    def test_addition(self):
        self.assertEqual(1 + 1, 2)

    def test_subtraction(self):
        self.assertEqual(2 - 1, 1)

    def helper_not_a_test(self):
        pass


class NotATestClass:
    def test_should_not_be_picked_up(self):
        pass
