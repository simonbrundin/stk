-- Kopplingar mellan kommunens resurser och MATCHis banor.
--
-- Körs av både dev och prod (Jobben db-mappings) och är idempotent.

INSERT INTO court_mappings (kommun_resource_id, kommun_resource_name, matchi_court_id, matchi_court_name) VALUES
    (628, 'Baldershallen 1', 11344, '1. Idrottshall'),
    (629, 'Baldershallen 2', 11345, '2. Idrottshall'),
    (630, 'Baldershallen 3', 12486, '3. Idrottshall'),
    (631, 'Baldershallen 4', 12487, '4. Idrottshall'),
    (632, 'Baldershallen 5', 12488, '5. Idrottshall'),
    (633, 'Baldershallen Squashbana 1', 3742, '1. Squash'),
    (634, 'Baldershallen Squashbana 2', 11594, '2. Squash'),
    (635, 'Baldershallen Squashbana 3', 11595, '3. Squash'),
    (636, 'Baldershallen Squashbana 4', 11596, '4. Squash'),
    (637, 'Baldershallen Squashbana 5', 11598, '5. Squash'),
    (751, 'Baldershallen Coworking-rum', 16157, 'Coworking (Endast klubben)')
ON CONFLICT (kommun_resource_id, matchi_court_id) DO NOTHING;
