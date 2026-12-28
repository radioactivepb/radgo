"""A HomeKit accessory for auth/homekit's interop test: hap.py PORT STATEFILE.

HAP-python (Apache-2.0) does all the work. The PIN is 123-45-678. Remove
STATEFILE to have it forget its pairings.
"""

import sys

from pyhap.accessory import Accessory
from pyhap.accessory_driver import AccessoryDriver

driver = AccessoryDriver(
    address="127.0.0.1",
    port=int(sys.argv[1]),
    persist_file=sys.argv[2],
    pincode=b"123-45-678",
)
driver.add_accessory(Accessory(driver, "Interop"))
driver.start()
