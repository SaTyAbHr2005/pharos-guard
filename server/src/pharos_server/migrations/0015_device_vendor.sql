-- Which vendor a device stands for. A row of vendor_people goes on to another device when somebody
-- signs in to Pharos for the first time, and the sessions of the old device stay. Without this,
-- nobody could tell any more that Pharos can only watch them (D-088).
ALTER TABLE devices ADD COLUMN vendor text CHECK (vendor IS NULL OR kind = 'vendor');
UPDATE devices AS device SET vendor = one.vendor FROM vendor_people AS one
    WHERE one.tenant_id = device.tenant_id AND one.device_id = device.device_id;

CREATE FUNCTION name_vendor_of_device() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    UPDATE public.devices AS device SET vendor = NEW.vendor
        WHERE device.tenant_id = NEW.tenant_id AND device.device_id = NEW.device_id
        AND device.vendor IS DISTINCT FROM NEW.vendor;
    RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION name_vendor_of_device FROM PUBLIC;
CREATE TRIGGER name_vendor_of_device AFTER INSERT OR UPDATE OF device_id ON vendor_people
    FOR EACH ROW EXECUTE FUNCTION name_vendor_of_device();
