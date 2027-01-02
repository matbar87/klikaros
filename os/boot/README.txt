KlikarOS

You can enter your Wi-Fi details now, before putting the card into the Raspberry Pi.
Create a file named wifi.txt next to this one, with two lines:

ssid=YourNetworkName
password=YourWifiPassword

The Raspberry Pi 1 and 2 have no Wi-Fi. Connect a network cable to them and skip this file.

The file disappears from the card after the first start.
Without it the panel creates its own network, KlikarOS-Setup, and shows its password on the keys.

Does the panel show only a logo, or nothing?
Connect your phone to the KlikarOS-Setup network with the password 12345678 and open http://192.168.4.1
If the Raspberry Pi is connected with a network cable, open http://klikaros.local
The page tells you what to check. The same is written to this card in the file PASSWORD.txt.

Author: Mateusz Barniak, mateusz@barniak.net, https://barniak.net/
Apache License 2.0. Licence texts are in the licencje directory.
