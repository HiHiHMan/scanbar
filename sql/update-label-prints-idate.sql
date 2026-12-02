USE [Inventory];
GO

-- เก็บวันที่นำเข้าที่ใช้จัดกลุ่ม Label งานโอนแยกจากเวลาที่เพิ่มรายการจริง
IF COL_LENGTH('dbo.Tbl_Label_PrintList', 'IDate') IS NULL
BEGIN
    ALTER TABLE [dbo].[Tbl_Label_PrintList]
    ADD [IDate] DATE NULL;
END;
GO

ALTER PROCEDURE [dbo].[Label_prints]
    @Action     NVARCHAR(30),
    @Barcode    NVARCHAR(100) = NULL,
    @Category   NVARCHAR(100) = NULL,
    @IDate      DATE = NULL,
    @ProductID  NVARCHAR(100) = NULL
AS
BEGIN
    SET NOCOUNT ON;
    SET XACT_ABORT ON;

    SET @Action = LOWER(LTRIM(RTRIM(@Action)));

    -- ใช้วันที่ของ SQL Server เป็นวันที่อ้างอิงเดียวกันทุก API
    IF @IDate IS NULL
        SET @IDate = CONVERT(DATE, GETDATE());

    -- 1. สร้างข้อมูล Label ใหม่จากแหล่งข้อมูลเดิม
    IF @Action = 'builddata'
    BEGIN
        BEGIN TRY
            BEGIN TRANSACTION;

            IF OBJECT_ID('tempdb..#labelProduct') IS NOT NULL
                DROP TABLE #labelProduct;

            SELECT
                MIN(p.ProductID) AS ProductID,
                l.Item_Description AS [Description],
                MIN(p.BarcodeNo) AS BarcodeNo,
                l.Location,
                s.Pack_Size,
                s.Sub_Pack_Size,
                s.Sub_Packs_Pack
            INTO #labelProduct
            FROM [DoubleCheckLoad].[dbo].[tblProduct] AS p
            LEFT JOIN [DATA_SORTATION].[dbo].[Data_RP13] AS l
                ON p.ProductID = l.Item_Name
            LEFT JOIN [DATA_SORTATION].[dbo].[Data_RP17] AS s
                ON p.ProductID = s.Item_Name
            GROUP BY
                l.Item_Description,
                l.Location,
                s.Pack_Size,
                s.Sub_Pack_Size,
                s.Sub_Packs_Pack;

            DELETE FROM [dbo].[Tbl_Label_Prints];

            INSERT INTO [dbo].[Tbl_Label_Prints]
            (
                ProductID, [Description], BarcodeNo, Location,
                PSize1, PSize2, PSize3
            )
            SELECT
                ProductID, [Description], BarcodeNo, Location,
                '1', Sub_Packs_Pack, Sub_Pack_Size
            FROM #labelProduct;

            COMMIT TRANSACTION;

            SELECT 'success' AS Result, 'buildData completed' AS Message;
        END TRY
        BEGIN CATCH
            IF @@TRANCOUNT > 0
                ROLLBACK TRANSACTION;
            THROW;
        END CATCH;

        RETURN;
    END;

    -- 2. เพิ่ม Barcode เข้า Box
    IF @Action = 'insert'
    BEGIN
        IF NULLIF(LTRIM(RTRIM(@Category)), '') IS NULL
            THROW 50002, 'Category is required.', 1;

        IF @Category = N'Label งานโอน'
        BEGIN
            IF @IDate IS NULL
                THROW 50007, 'IDate is required for Label งานโอน.', 1;

            SET @Barcode = @ProductID;
        END;

        IF NULLIF(LTRIM(RTRIM(@Barcode)), '') IS NULL
            THROW 50001, 'Barcode is required.', 1;

        IF @Category = N'Label งานโอน'
        BEGIN
            IF NOT EXISTS
            (
                SELECT 1
                FROM [dbo].[Tbl_Label_PrintList]
                WHERE [Barcode] = @Barcode
                  AND [Category] = @Category
                  AND [IDate] = @IDate
            )
            BEGIN
                INSERT INTO [dbo].[Tbl_Label_PrintList]
                    ([Barcode], [Category], [CreateAt], [IDate])
                VALUES
                    (@Barcode, @Category, GETDATE(), @IDate);
            END;
        END
        ELSE
        BEGIN
            IF NOT EXISTS
            (
                SELECT 1
                FROM [dbo].[Tbl_Label_PrintList]
                WHERE [Barcode] = @Barcode
                  AND [Category] = @Category
            )
            BEGIN
                INSERT INTO [dbo].[Tbl_Label_PrintList]
                    ([Barcode], [Category], [CreateAt])
                VALUES
                    (@Barcode, @Category, GETDATE());
            END;
        END;

        SELECT 'success' AS Result, 'Barcode added' AS Message;
        RETURN;
    END;

    -- 3. ลบรายการ Label
    IF @Action = 'delete'
    BEGIN
        IF @Category = N'Label งานโอน'
        BEGIN
            IF @IDate IS NULL
                THROW 50007, 'IDate is required for Label งานโอน.', 1;

            SET @Barcode = @ProductID;

            IF NULLIF(LTRIM(RTRIM(@Barcode)), '') IS NOT NULL
            BEGIN
                DELETE FROM [dbo].[Tbl_Label_PrintList]
                WHERE [Barcode] = @Barcode
                  AND [Category] = @Category
                  AND [IDate] = @IDate;
            END
            ELSE
            BEGIN
                DELETE FROM [dbo].[Tbl_Label_PrintList]
                WHERE [Category] = @Category
                  AND [IDate] = @IDate;
            END;

            SELECT @@ROWCOUNT AS DeletedRows;
            RETURN;
        END;

        IF NULLIF(LTRIM(RTRIM(@Barcode)), '') IS NOT NULL
           AND NULLIF(LTRIM(RTRIM(@Category)), '') IS NULL
            THROW 50006, 'Category is required when deleting by Barcode.', 1;

        IF NULLIF(LTRIM(RTRIM(@Barcode)), '') IS NOT NULL
        BEGIN
            DELETE FROM [dbo].[Tbl_Label_PrintList]
            WHERE [Barcode] = @Barcode
              AND [Category] = @Category;
        END
        ELSE IF NULLIF(LTRIM(RTRIM(@Category)), '') IS NOT NULL
        BEGIN
            DELETE FROM [dbo].[Tbl_Label_PrintList]
            WHERE [Category] = @Category;
        END
        ELSE
        BEGIN
            THROW 50003, 'Specify Barcode or Category to delete.', 1;
        END;

        SELECT @@ROWCOUNT AS DeletedRows;
        RETURN;
    END;

    -- 4. ดึงข้อมูล Label ทั้งหมด
    IF @Action = 'getlabels'
    BEGIN
        SELECT TOP (200) *
        FROM [dbo].[Tbl_Label_Prints];
        RETURN;
    END;

    -- 5. ค้นหา Label ด้วย ProductID
    IF @Action = 'searchlabels'
    BEGIN
        IF NULLIF(LTRIM(RTRIM(@ProductID)), '') IS NULL
            THROW 50005, 'ProductID is required.', 1;

        IF @Category = N'Label งานโอน'
        BEGIN
            IF @IDate IS NULL
                THROW 50007, 'IDate is required for Label งานโอน.', 1;

            SELECT TOP (10)
                [ProductID], [Description], [Wh], [Location], [Qty]
            FROM [dbo].[Tbl_LabelTransfer_Prints]
            WHERE [ProductID] = @ProductID
              AND [ImportDate] >= @IDate
              AND [ImportDate] < DATEADD(DAY, 1, @IDate)
            ORDER BY [ImportDate] DESC;

            RETURN;
        END;

        SELECT TOP (10) *
        FROM [dbo].[Tbl_Label_Prints]
        WHERE [ProductID] = @ProductID;
        RETURN;
    END;

    -- 6. ดึงรายการ Label ทั่วไป
    IF @Action = 'getprintlist'
    BEGIN
        SELECT
            pl.[Barcode], pl.[Category], pl.[CreateAt],
            lp.[ProductID], lp.[Description], lp.[BarcodeNo],
            lp.[Location], lp.[PSize1], lp.[PSize2], lp.[PSize3]
        FROM [dbo].[Tbl_Label_PrintList] AS pl
        LEFT JOIN [dbo].[Tbl_Label_Prints] AS lp
            ON lp.[BarcodeNo] = pl.[Barcode]
        ORDER BY pl.[CreateAt] DESC, pl.[Category], pl.[Barcode];
        RETURN;
    END;

    -- 7. ดึงรายการ Label งานโอน เฉพาะวันที่นำเข้า
    IF @Action = 'getprintlistTransfer'
    BEGIN
        IF @IDate IS NULL
            THROW 50007, 'IDate is required for Label งานโอน.', 1;

        SELECT
            LP.[Barcode],
            LP.[Category],
            LP.[CreateAt],
            TP.[ProductID],
            TP.[Description],
            TP.[Wh],
            TP.[Location],
            TP.[Qty]
        FROM [dbo].[Tbl_Label_PrintList] AS LP
        INNER JOIN [dbo].[Tbl_LabelTransfer_Prints] AS TP
            ON LP.[Barcode] = TP.[ProductID]
           AND TP.[ImportDate] >= @IDate
           AND TP.[ImportDate] < DATEADD(DAY, 1, @IDate)
        WHERE LP.[Category] = N'Label งานโอน'
          AND LP.[IDate] = @IDate
        ORDER BY LP.[CreateAt] DESC;

        RETURN;
    END;

    THROW 50004, 'Invalid Action.', 1;
END;
GO
