"""Order tests -- 6 tests, one of them RED on purpose.

`test_shipped_orders_cannot_be_cancelled` fails by default so you always have
a failure to look at: red streaming, the traceback in the verbose pane, and
`f` (re-run failed). Set DEMO_ALL_GREEN=1 to make it pass.
"""
import os
from decimal import Decimal

from django.test import TestCase

from catalog.models import Product
from orders.models import Order

ALL_GREEN = os.environ.get("DEMO_ALL_GREEN") == "1"


class OrderTotalTests(TestCase):
    @classmethod
    def setUpTestData(cls):
        cls.product = Product.objects.create(
            name="Desk Chair", sku="CHR-001", price=Decimal("120.00"), stock=10
        )

    def make_order(self, reference, **kwargs):
        return Order.objects.create(
            reference=reference,
            product=self.product,
            unit_price=kwargs.pop("unit_price", Decimal("120.00")),
            **kwargs,
        )

    def test_total_multiplies_unit_price_by_quantity(self):
        order = self.make_order("ORD-001", quantity=3)
        self.assertEqual(order.total, Decimal("360.00"))

    def test_total_of_single_unit_is_the_unit_price(self):
        order = self.make_order("ORD-002")
        self.assertEqual(order.total, Decimal("120.00"))

    def test_new_orders_start_as_draft(self):
        order = self.make_order("ORD-003")
        self.assertEqual(order.status, Order.DRAFT)

    def test_reference_must_be_unique(self):
        self.make_order("ORD-004")
        with self.assertRaises(Exception):
            self.make_order("ORD-004")


class OrderCancellationTests(TestCase):
    @classmethod
    def setUpTestData(cls):
        cls.product = Product.objects.create(
            name="Monitor", sku="MON-001", price=Decimal("300.00"), stock=4
        )

    def test_placed_orders_can_be_cancelled(self):
        order = Order.objects.create(
            reference="ORD-100",
            product=self.product,
            unit_price=Decimal("300.00"),
            status=Order.PLACED,
        )
        order.cancel()
        order.refresh_from_db()
        self.assertEqual(order.status, Order.CANCELLED)

    def test_shipped_orders_cannot_be_cancelled(self):
        """FAILS BY DEFAULT -- see the module docstring."""
        order = Order.objects.create(
            reference="ORD-101",
            product=self.product,
            unit_price=Decimal("300.00"),
            status=Order.SHIPPED,
        )
        if ALL_GREEN:
            self.assertFalse(order.can_cancel())
            return
        # The sample bug: a shipped order is (wrongly) expected to be
        # cancellable, so this assertion blows up with a real traceback.
        self.assertTrue(
            order.can_cancel(),
            "shipped orders were expected to be cancellable (they are not)",
        )
