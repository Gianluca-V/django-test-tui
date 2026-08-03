"""Settings for the sample project.

Database connection details come from the environment so the same settings
module works for the Compose-managed Postgres, an already-running local
Postgres, or a CI service container. The defaults match docker-compose.yml.
"""
import os
from pathlib import Path

BASE_DIR = Path(__file__).resolve().parent.parent

SECRET_KEY = "sample-project-not-a-real-secret"
DEBUG = True
ALLOWED_HOSTS: list[str] = []

INSTALLED_APPS = [
    "django.contrib.contenttypes",
    "django.contrib.auth",
    "catalog",
    "orders",
    "accounts",
]

MIDDLEWARE: list[str] = []

ROOT_URLCONF = "config.urls"

WSGI_APPLICATION = "config.wsgi.application"

DATABASES = {
    "default": {
        "ENGINE": "django.db.backends.postgresql",
        "NAME": os.environ.get("POSTGRES_DB", "sampledb"),
        "USER": os.environ.get("POSTGRES_USER", "sample"),
        "PASSWORD": os.environ.get("POSTGRES_PASSWORD", "sample"),
        "HOST": os.environ.get("POSTGRES_HOST", "127.0.0.1"),
        "PORT": os.environ.get("POSTGRES_PORT", "55432"),
    }
}

DEFAULT_AUTO_FIELD = "django.db.models.BigAutoField"

USE_TZ = True
TIME_ZONE = "UTC"
LANGUAGE_CODE = "en-us"
