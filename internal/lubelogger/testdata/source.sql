-- A synthetic LubeLogger database: the parts of its schema Shadetree reads,
-- with made-up vehicles and fuel records shaped like LubeLogger's JSON.
CREATE SCHEMA app;
CREATE TABLE app.vehicles (id integer PRIMARY KEY, data jsonb NOT NULL);
CREATE TABLE app.gasrecords (id integer PRIMARY KEY, vehicleid integer NOT NULL, data jsonb NOT NULL);

INSERT INTO app.vehicles (id, data) VALUES
(1, '{"Id": 1, "Year": 1999, "Make": "Example", "Model": "Roadster", "LicensePlate": " TEST-001 ",
      "IsElectric": false, "UseHours": false, "IsDiesel": false, "Tags": [],
      "ExtraFields": [{"Name": "Road Trip CSV", "Value": "Roadster.csv", "IsRequired": false},
                      {"Name": "VIN", "Value": "TESTVIN0000000001", "IsRequired": false}]}'),
(2, '{"Id": 2, "Year": 0, "Make": "", "Model": "", "LicensePlate": "",
      "IsElectric": false, "UseHours": false, "ExtraFields": []}'),
(3, '{"Id": 3, "Year": 2020, "Make": "Sample", "Model": "Hauler", "LicensePlate": "TEST-003",
      "IsElectric": false, "UseHours": false, "ExtraFields": []}');

INSERT INTO app.gasrecords (id, vehicleid, data) VALUES
-- Directly entered, full.
(10, 1, '{"Id": 10, "VehicleId": 1, "Date": "2024-03-05T00:00:00", "Mileage": 1000, "Gallons": 10.125,
       "Cost": 35.43, "IsFillToFull": true, "MissedFuelUp": false, "Notes": "Topped off", "Tags": [], "Files": [],
       "ExtraFields": [{"Name": "Location", "Value": "Example Station ", "IsRequired": false}]}'),
-- Copies made by the Road Trip sync tool, with and without a Road Trip note
-- or station.
(11, 1, '{"Id": 11, "VehicleId": 1, "Date": "2024-03-10T00:00:00", "Mileage": 1100, "Gallons": 10.13,
       "Cost": 35.46, "IsFillToFull": true, "MissedFuelUp": false,
       "Notes": "Road trip\n10.13 gallons @ $3.50 from Example Fuel", "ExtraFields": []}'),
(12, 1, '{"Id": 12, "VehicleId": 1, "Date": "2024-03-15T00:00:00", "Mileage": 1150, "Gallons": 8,
       "Cost": 27.67, "IsFillToFull": true, "MissedFuelUp": false,
       "Notes": "8.00 gallons @ $3.46 from", "ExtraFields": []}'),
-- Directly entered, partial, after a missed fill. Its note resembles the sync
-- tool's text, but not at the end.
(13, 1, '{"Id": 13, "VehicleId": 1, "Date": "2024-03-20T00:00:00", "Mileage": 1210, "Gallons": 5.5,
       "Cost": 0, "IsFillToFull": false, "MissedFuelUp": true,
       "Notes": "5.00 gallons @ $3.00 from Example\nedited later", "ExtraFields": []}'),
-- Directly entered on the night clocks fall back in America/Chicago, with
-- values that round.
(14, 2, '{"Id": 14, "VehicleId": 2, "Date": "2024-11-03T00:00:00", "Mileage": 52, "Gallons": 1.00005,
       "Cost": 4.005, "IsFillToFull": true, "MissedFuelUp": false, "Notes": "", "ExtraFields": []}'),
(15, 2, '{"Id": 15, "VehicleId": 2, "Date": "2024-11-04T00:00:00", "Mileage": 60, "Gallons": 1,
       "Cost": 4, "IsFillToFull": true, "MissedFuelUp": false,
       "Notes": "1.00 gallons @ $4.00 from Example Fuel", "ExtraFields": []}');
