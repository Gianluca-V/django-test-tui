"""Catalog tests -- 6 tests, all green.

This app is the "happy path" of the sample suite: it exercises live green
streaming, output captured on a PASSING test (which `manage.py test` throws
away), and a deliberately slow test so the run screen has something to
animate.
"""
import time
from decimal import Decimal

from django.test import TestCase

from catalog.models import Product


class ProductModelTests(TestCase):
    def setUp(self):
        self.product = Product.objects.create(
            name="Desk Lamp", sku="LAMP-001", price=Decimal("40.00"), stock=5
        )

    def test_str_includes_sku_and_name(self):
        self.assertEqual(str(self.product), "LAMP-001 - Desk Lamp")

    def test_in_stock_reflects_stock_level(self):
        self.assertTrue(self.product.in_stock)
        self.product.stock = 0
        self.assertFalse(self.product.in_stock)

    def test_discounted_price_rounds_to_cents(self):
        self.assertEqual(self.product.discounted_price(15), Decimal("34.00"))
        self.assertEqual(self.product.discounted_price(0), Decimal("40.00"))

    def test_discounted_price_rejects_out_of_range_percent(self):
        with self.assertRaises(ValueError):
            self.product.discounted_price(150)


class ProductQueryTests(TestCase):
    @classmethod
    def setUpTestData(cls):
        Product.objects.create(
            name="Notebook", sku="NB-001", price=Decimal("3.50"), stock=100
        )
        Product.objects.create(
            name="Archived Pen", sku="PEN-001", price=Decimal("1.20"), is_active=False
        )

    def test_default_ordering_is_by_name(self):
        # Printed on a PASSING test on purpose: Django hides this, the TUI
        # keeps it in the verbose detail pane.
        names = list(Product.objects.values_list("name", flat=True))
        print(f"catalog ordering -> {names}")
        self.assertEqual(names, ["Archived Pen", "Notebook"])

    def test_slow_active_filter(self):
        # Deliberately slow so the live run screen has a visible long test.
        time.sleep(1.5)
        active = Product.objects.filter(is_active=True)
        self.assertEqual([p.sku for p in active], ["NB-001"])
