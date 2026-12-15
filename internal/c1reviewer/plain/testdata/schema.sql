-- Reviewer fixture for C1. grp is an ordinary column; the kit refuses a declared table with a team column.
CREATE TABLE requests (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL, grp TEXT, body TEXT NOT NULL);
CREATE TABLE comments (id INTEGER PRIMARY KEY, request_id INTEGER NOT NULL REFERENCES requests(id) ON DELETE CASCADE, grp TEXT, body TEXT NOT NULL);
CREATE TABLE resources (id INTEGER PRIMARY KEY, grp TEXT, body TEXT NOT NULL);
CREATE TABLE bookings (id INTEGER PRIMARY KEY, resource_id INTEGER NOT NULL REFERENCES resources(id) ON DELETE CASCADE, booker_email TEXT NOT NULL, grp TEXT, body TEXT NOT NULL);
CREATE TABLE recipes (id INTEGER PRIMARY KEY, author_email TEXT NOT NULL, grp TEXT, shared INTEGER NOT NULL DEFAULT 0, body TEXT NOT NULL);
CREATE TABLE notices (id INTEGER PRIMARY KEY, grp TEXT, body TEXT NOT NULL);
CREATE TABLE loans (id INTEGER PRIMARY KEY, borrower_email TEXT NOT NULL, lent_by TEXT NOT NULL, grp TEXT, body TEXT NOT NULL);
