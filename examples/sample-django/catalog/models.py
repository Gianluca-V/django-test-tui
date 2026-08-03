from decimal import Decimal

from django.db import models


class Product(models.Model):
    """A sellable item, priced in a single currency."""

    name = models.CharField(max_length=120)
    sku = models.CharField(max_length=32, unique=True)
    price = models.DecimalField(max_digits=10, decimal_places=2)
    stock = models.PositiveIntegerField(default=0)
    is_active = models.BooleanField(default=True)

    class Meta:
        ordering = ["name"]

    def __str__(self):
        return f"{self.sku} - {self.name}"

    @property
    def in_stock(self):
        return self.stock > 0

    def discounted_price(self, percent):
        """Return the price with `percent` off, rounded to cents."""
        if not 0 <= percent <= 100:
            raise ValueError("percent must be between 0 and 100")
        factor = Decimal(100 - percent) / Decimal(100)
        return (self.price * factor).quantize(Decimal("0.01"))
