from decimal import Decimal

from django.db import models


class Order(models.Model):
    """A customer order for a single product line."""

    DRAFT = "draft"
    PLACED = "placed"
    SHIPPED = "shipped"
    CANCELLED = "cancelled"
    STATUS_CHOICES = [
        (DRAFT, "Draft"),
        (PLACED, "Placed"),
        (SHIPPED, "Shipped"),
        (CANCELLED, "Cancelled"),
    ]

    reference = models.CharField(max_length=32, unique=True)
    product = models.ForeignKey(
        "catalog.Product", on_delete=models.PROTECT, related_name="orders"
    )
    quantity = models.PositiveIntegerField(default=1)
    unit_price = models.DecimalField(max_digits=10, decimal_places=2)
    status = models.CharField(max_length=16, choices=STATUS_CHOICES, default=DRAFT)
    created_at = models.DateTimeField(auto_now_add=True)

    class Meta:
        ordering = ["reference"]

    def __str__(self):
        return self.reference

    @property
    def total(self):
        return (self.unit_price * self.quantity).quantize(Decimal("0.01"))

    def can_cancel(self):
        return self.status in (self.DRAFT, self.PLACED)

    def cancel(self):
        if not self.can_cancel():
            raise ValueError(f"cannot cancel an order in status {self.status!r}")
        self.status = self.CANCELLED
        self.save(update_fields=["status"])
