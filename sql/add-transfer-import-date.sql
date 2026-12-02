-- Run once on the Inventory database before deploying the ImportDate application update.
USE [Inventory];
GO

IF COL_LENGTH('dbo.Tbl_LabelTransfer_Prints', 'ImportDate') IS NULL
BEGIN
    ALTER TABLE [dbo].[Tbl_LabelTransfer_Prints]
    ADD [ImportDate] DATETIME2(0) NULL;
END;
GO
