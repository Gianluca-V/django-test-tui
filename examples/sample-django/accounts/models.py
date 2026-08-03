from django.db import models


class Profile(models.Model):
    """A lightweight account profile, independent of django.contrib.auth."""

    username = models.CharField(max_length=64, unique=True)
    email = models.EmailField()
    is_verified = models.BooleanField(default=False)
    login_count = models.PositiveIntegerField(default=0)

    class Meta:
        ordering = ["username"]

    def __str__(self):
        return self.username

    @property
    def display_name(self):
        return self.username.replace(".", " ").title()

    def verify(self):
        self.is_verified = True
        self.save(update_fields=["is_verified"])

    def record_login(self):
        if not self.is_verified:
            raise PermissionError("an unverified profile cannot log in")
        self.login_count += 1
        self.save(update_fields=["login_count"])
